package k8s_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	ca "github.com/convox/convox/provider/k8s/pkg/apis/convox/v1"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func testBuildExport(t *testing.T, stub func(dst string) ([]byte, error), fn func(*k8s.Provider, func() [][]string)) {
	t.Setenv("TMPDIR", "/tmp")

	orig := *k8s.SkopeoExecForTest
	t.Cleanup(func() { *k8s.SkopeoExecForTest = orig })

	var calls [][]string
	*k8s.SkopeoExecForTest = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		return stub(strings.TrimPrefix(args[len(args)-1], "oci-archive:"))
	}

	testProvider(t, func(p *k8s.Provider) {
		kk, ok := p.Cluster.(*fake.Clientset)
		require.True(t, ok)
		require.NoError(t, appCreate(kk, "rack1", "app1"))
		require.NoError(t, releaseCreate(p.Convox, "rack1-app1", "release1", "basic"))

		spec, err := buildFixture("multisvc")
		require.NoError(t, err)
		spec.Release = "release1"
		_, err = p.Convox.ConvoxV1().Builds("rack1-app1").Create(&ca.Build{
			ObjectMeta: am.ObjectMeta{Name: "build1", Labels: map[string]string{"app": "app1"}},
			Spec:       *spec,
		})
		require.NoError(t, err)

		fn(p, func() [][]string { return calls })
	})
}

func TestBuildExportArchive(t *testing.T) {
	testBuildExport(t, func(dst string) ([]byte, error) {
		return nil, os.WriteFile(dst, []byte("x"), 0600)
	}, func(p *k8s.Provider, calls func() [][]string) {
		var buf bytes.Buffer
		require.NoError(t, p.BuildExport("app1", "build1", &buf))

		require.Len(t, calls(), 2)
		tmp := filepath.Dir(strings.TrimPrefix(calls()[0][7], "oci-archive:"))
		for i, svc := range []string{"web", "worker"} {
			require.Equal(t, []string{
				"--tmpdir", tmp, "copy", "--all", "--src-creds", "un1:pw1",
				"docker://repo1:" + svc + ".BUILD1",
				"oci-archive:" + filepath.Join(tmp, svc+".BUILD1.tar"),
			}, calls()[i])
		}

		_, err := os.Stat(tmp)
		require.True(t, os.IsNotExist(err), "temp dir %s left behind", tmp)

		gz, err := gzip.NewReader(&buf)
		require.NoError(t, err)
		tr := tar.NewReader(gz)

		var names []string
		var build structs.Build
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			require.NoError(t, err)
			names = append(names, h.Name)
			if h.Name == "build.json" {
				require.NoError(t, json.NewDecoder(tr).Decode(&build))
			}
		}

		require.Equal(t, []string{"build.json", "", "web.BUILD1.tar", "worker.BUILD1.tar"}, names)
		require.Equal(t, "BUILD1", build.Id)
		require.Equal(t, "release1", build.Release)
	})
}

func TestBuildExportCopyFailure(t *testing.T) {
	testBuildExport(t, func(dst string) ([]byte, error) {
		if strings.HasSuffix(dst, "/worker.BUILD1.tar") {
			return []byte("manifest unknown"), errors.New("exit status 1")
		}
		return nil, os.WriteFile(dst, []byte("x"), 0600)
	}, func(p *k8s.Provider, calls func() [][]string) {
		var buf bytes.Buffer
		err := p.BuildExport("app1", "build1", &buf)
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to export image for service worker - exit status 1")
		require.Contains(t, err.Error(), "manifest unknown")
		require.Zero(t, buf.Len())

		require.Len(t, calls(), 2)
		tmp := filepath.Dir(strings.TrimPrefix(calls()[0][7], "oci-archive:"))
		_, err = os.Stat(tmp)
		require.True(t, os.IsNotExist(err), "temp dir %s left behind", tmp)
	})
}

func TestBuildImportRemovesTempDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	require.NoError(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "web.B1.tar", Mode: 0600, Size: 5}))
	_, err := tw.Write([]byte("image"))
	require.NoError(t, err)
	require.NoError(t, tw.Flush())
	require.NoError(t, gz.Flush())
	buf.WriteString("garbage")

	testProvider(t, func(p *k8s.Provider) {
		_, err := p.BuildImport("app1", &buf)
		require.Error(t, err)

		entries, err := os.ReadDir(tmp)
		require.NoError(t, err)
		require.Empty(t, entries)
	})
}
