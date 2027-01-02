package k8s_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestBuildUpdateLogs(t *testing.T) {
	const own = "object://app1/build/BUILD1/logs"

	tests := []struct {
		Name string
		Logs string
		Err  string
	}{
		{Name: "Own", Logs: "object://app1/build/OTHER/logs"},
		{Name: "Empty", Logs: ""},
		{Name: "OtherScheme", Logs: "https://example.org/logs"},
		{Name: "OtherApp", Logs: "object://app2/build/B2/logs", Err: "invalid build logs: object://app2/build/B2/logs"},
		{Name: "NoApp", Logs: "object:///app2/build/B2/logs", Err: "invalid build logs: object:///app2/build/B2/logs"},
		{Name: "DotSegments", Logs: "object://app1/../app2/build/B2/logs", Err: "invalid build logs: object://app1/../app2/build/B2/logs"},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				require.NoError(t, appCreate(p.Cluster, "rack1", "app1"))
				require.NoError(t, buildCreate(p.Convox, "rack1-app1", "build1", "basic"))

				_, err := p.BuildUpdate("app1", "BUILD1", structs.BuildUpdateOptions{Logs: options.String(own)})
				require.NoError(t, err)

				_, err = p.BuildUpdate("app1", "BUILD1", structs.BuildUpdateOptions{Logs: options.String(test.Logs), Status: options.String("complete")})

				b, gerr := p.BuildGet("app1", "BUILD1")
				require.NoError(t, gerr)

				if test.Err == "" {
					require.NoError(t, err)
					require.Equal(t, test.Logs, b.Logs)
					require.Equal(t, "complete", b.Status)
					return
				}

				require.EqualError(t, err, test.Err)
				var herr *structs.HttpError
				require.ErrorAs(t, err, &herr)
				require.Equal(t, 400, herr.Code())
				require.Equal(t, own, b.Logs)
				require.Empty(t, b.Status)
			})
		})
	}
}

type archiveEntry struct{ name, data string }

func buildArchive(t *testing.T, entries ...archiveEntry) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		require.NoError(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: e.name, Mode: 0600, Size: int64(len(e.data))}))
		_, err := io.WriteString(tw, e.data)
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())

	return &buf
}

func archiveNames(t *testing.T, r io.Reader) []string {
	t.Helper()

	gz, err := gzip.NewReader(r)
	require.NoError(t, err)

	var names []string
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return names
		}
		require.NoError(t, err)
		names = append(names, h.Name)
	}
}

func buildJSON(t *testing.T, logs string) archiveEntry {
	t.Helper()

	data, err := json.Marshal(structs.Build{Id: "BUILD1", Logs: logs, Manifest: "services:\n  web:\n    port: 5000\n"})
	require.NoError(t, err)

	return archiveEntry{"build.json", string(data)}
}

func testBuildCopy(t *testing.T, fn func(p *k8s.Provider)) {
	t.Helper()

	testBuildExport(t, func(dst string) ([]byte, error) {
		if strings.HasPrefix(dst, "docker://") {
			return nil, nil
		}
		return nil, os.WriteFile(dst, []byte("image"), 0600)
	}, func(p *k8s.Provider, _ func() [][]string) {
		p.Storage = t.TempDir()

		aa, ok := p.Atom.(*atom.MockInterface)
		require.True(t, ok)
		aa.On("Status", "rack1-app2", "app").Return("Running", "R1234567", nil).Maybe()
		require.NoError(t, appCreate(p.Cluster, "rack1", "app2"))

		fn(p)
	})
}

func readBuildLogs(t *testing.T, p *k8s.Provider, app, id string) string {
	t.Helper()

	r, err := p.BuildLogs(app, id, structs.LogsOptions{})
	require.NoError(t, err)
	defer r.Close()

	data, err := io.ReadAll(r)
	require.NoError(t, err)

	return string(data)
}

func TestBuildCopyKeepsLogs(t *testing.T) {
	testBuildCopy(t, func(p *k8s.Provider) {
		o, err := p.ObjectStore("app1", "build/BUILD1/logs", strings.NewReader("line1\nline2\n"), structs.ObjectStoreOptions{})
		require.NoError(t, err)
		_, err = p.BuildUpdate("app1", "BUILD1", structs.BuildUpdateOptions{Logs: options.String(o.Url)})
		require.NoError(t, err)

		var buf bytes.Buffer
		require.NoError(t, p.BuildExport("app1", "build1", &buf))

		b, err := p.BuildImport("app2", &buf)
		require.NoError(t, err)
		require.Equal(t, "complete", b.Status)
		require.NotEmpty(t, b.Release)
		require.Equal(t, "object://app2/build/"+b.Id+"/logs", b.Logs)

		require.Equal(t, "line1\nline2\n", readBuildLogs(t, p, "app2", b.Id))
		require.Equal(t, "line1\nline2\n", readBuildLogs(t, p, "app1", "BUILD1"))
	})
}

func TestBuildExportWithoutLogs(t *testing.T) {
	for name, logs := range map[string]string{
		"None":        "",
		"OtherApp":    "object://app2/build/B2/logs",
		"DotSegments": "object://app1/../app2/build/B2/logs",
		"Gone":        "object://app1/build/GONE/logs",
	} {
		t.Run(name, func(t *testing.T) {
			testBuildCopy(t, func(p *k8s.Provider) {
				_, err := p.ObjectStore("app2", "build/B2/logs", strings.NewReader("logs of app2"), structs.ObjectStoreOptions{})
				require.NoError(t, err)

				kb, err := p.Convox.ConvoxV1().Builds("rack1-app1").Get("build1", am.GetOptions{})
				require.NoError(t, err)
				kb.Spec.Logs = logs
				_, err = p.Convox.ConvoxV1().Builds("rack1-app1").Update(kb)
				require.NoError(t, err)

				var buf bytes.Buffer
				require.NoError(t, p.BuildExport("app1", "build1", &buf))

				require.Equal(t, []string{"build.json", "", "web.BUILD1.tar", "worker.BUILD1.tar"}, archiveNames(t, &buf))
			})
		})
	}
}

func TestBuildImportLogs(t *testing.T) {
	log := archiveEntry{"build.log", "the log"}
	image := archiveEntry{"web.BUILD1.tar", "image"}

	tests := []struct {
		Name    string
		Entries []archiveEntry
		Logs    string
		Stored  bool
	}{
		{Name: "OtherApp", Entries: []archiveEntry{buildJSON(t, "object://app1/build/BUILD1/logs"), image}},
		{Name: "DotSegments", Entries: []archiveEntry{buildJSON(t, "object://app2/../app1/build/BUILD1/logs"), image}},
		{Name: "OtherScheme", Entries: []archiveEntry{buildJSON(t, "https://example.org/logs"), image}},
		{Name: "SameApp", Entries: []archiveEntry{buildJSON(t, "object://app2/build/BUILD1/logs"), image}, Logs: "object://app2/build/BUILD1/logs"},
		{Name: "Carried", Entries: []archiveEntry{buildJSON(t, "object://app1/build/BUILD1/logs"), log, image}, Stored: true},
		{Name: "CarriedSameApp", Entries: []archiveEntry{buildJSON(t, "object://app2/build/BUILD1/logs"), log, image}, Stored: true},
		{Name: "CarriedFirst", Entries: []archiveEntry{log, image, buildJSON(t, "")}, Stored: true},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			testBuildCopy(t, func(p *k8s.Provider) {
				_, err := p.ObjectStore("app1", "build/BUILD1/logs", strings.NewReader("logs of app1"), structs.ObjectStoreOptions{})
				require.NoError(t, err)

				b, err := p.BuildImport("app2", buildArchive(t, test.Entries...))
				require.NoError(t, err)
				require.Equal(t, "complete", b.Status)
				require.NotEmpty(t, b.Release)

				got, err := p.BuildGet("app2", b.Id)
				require.NoError(t, err)

				if test.Stored {
					require.Equal(t, "object://app2/build/"+b.Id+"/logs", got.Logs)
					require.Equal(t, "the log", readBuildLogs(t, p, "app2", b.Id))
					return
				}
				require.Equal(t, test.Logs, got.Logs)
			})
		})
	}
}

func TestBuildImportPushFailureStoresNoLogs(t *testing.T) {
	testBuildExport(t, func(string) ([]byte, error) {
		return nil, errors.New("exit status 1")
	}, func(p *k8s.Provider, _ func() [][]string) {
		p.Storage = t.TempDir()

		_, err := p.BuildImport("app1", buildArchive(t, buildJSON(t, ""), archiveEntry{"build.log", "the log"}, archiveEntry{"web.BUILD1.tar", "image"}))
		require.Error(t, err)

		_, err = os.Stat(filepath.Join(p.Storage, "objects"))
		require.True(t, os.IsNotExist(err))
	})
}

func TestBuildLogsOfAnotherApp(t *testing.T) {
	for name, logs := range map[string]string{
		"OtherApp":    "object://app2/build/B2/logs",
		"NoApp":       "object:///app2/build/B2/logs",
		"DotSegments": "object://app1/../app2/build/B2/logs",
		"Encoded":     "object://app1/%2e%2e/app2/build/B2/logs",
	} {
		for _, status := range []string{"complete", "created"} {
			t.Run(name+" "+status, func(t *testing.T) {
				testProvider(t, func(p *k8s.Provider) {
					p.Storage = t.TempDir()
					_, err := p.ObjectStore("app2", "build/B2/logs", strings.NewReader("logs of app2"), structs.ObjectStoreOptions{})
					require.NoError(t, err)

					require.NoError(t, buildCreate(p.Convox, "rack1-app1", "build1", "basic"))
					kb, err := p.Convox.ConvoxV1().Builds("rack1-app1").Get("build1", am.GetOptions{})
					require.NoError(t, err)
					kb.Spec.Logs, kb.Spec.Status = logs, status
					kb, err = p.Convox.ConvoxV1().Builds("rack1-app1").Update(kb)
					require.NoError(t, err)

					r, err := p.BuildLogs("app1", "BUILD1", structs.LogsOptions{})
					if status == "complete" {
						require.EqualError(t, err, "unable to read logs for build: BUILD1")
						return
					}
					require.NoError(t, err)

					kb.Spec.Status = "complete"
					_, err = p.Convox.ConvoxV1().Builds("rack1-app1").Update(kb)
					require.NoError(t, err)

					data, err := io.ReadAll(r)
					require.NoError(t, err)
					require.Empty(t, string(data))
				})
			})
		}
	}
}

type failingStorage struct{ read io.Reader }

func (s failingStorage) ObjectFetch(_, _ string) (io.ReadCloser, error) {
	return io.NopCloser(s.read), nil
}

func (failingStorage) ObjectStore(_, _ string, _ io.Reader, _ structs.ObjectStoreOptions) (*structs.Object, error) {
	return nil, errors.New("store unavailable")
}

func TestBuildCopyStorageFailure(t *testing.T) {
	testBuildCopy(t, func(p *k8s.Provider) {
		_, err := p.BuildUpdate("app1", "BUILD1", structs.BuildUpdateOptions{Logs: options.String("object://app1/build/BUILD1/logs")})
		require.NoError(t, err)

		cut := failingStorage{read: io.MultiReader(strings.NewReader("line1"), iotest.ErrReader(errors.New("connection reset")))}

		var buf bytes.Buffer
		require.NoError(t, p.ExportBuild(cut, "app1", "build1", &buf))
		require.Equal(t, []string{"build.json", "", "web.BUILD1.tar", "worker.BUILD1.tar"}, archiveNames(t, &buf))

		b, err := p.ImportBuild(cut, "app2", buildArchive(t, buildJSON(t, "object://app2/build/BUILD1/logs"), archiveEntry{"build.log", "the log"}, archiveEntry{"web.BUILD1.tar", "image"}))
		require.NoError(t, err)
		require.Equal(t, "complete", b.Status)
		require.NotEmpty(t, b.Release)
		require.Equal(t, "object://app2/build/BUILD1/logs", b.Logs)
	})
}
