package k8s_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var errClientGone = errors.New("client gone")

// streamRecorder records explicit WriteHeader calls and the body length at each flush.
type streamRecorder struct {
	mu      sync.Mutex
	header  http.Header
	codes   []int
	body    bytes.Buffer
	flushes []int
	broken  bool
}

func (r *streamRecorder) Header() http.Header { return r.header }

func (r *streamRecorder) WriteHeader(code int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.codes = append(r.codes, code)
}

func (r *streamRecorder) Write(data []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.broken {
		return 0, errClientGone
	}
	return r.body.Write(data)
}

func (r *streamRecorder) Flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flushes = append(r.flushes, r.body.Len())
}

func (r *streamRecorder) snapshot() ([]int, []byte, []int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int(nil), r.codes...), append([]byte(nil), r.body.Bytes()...), append([]int(nil), r.flushes...)
}

func (r *streamRecorder) waitFlushes(n int) error {
	for i := 0; i < 1000; i++ {
		if _, _, flushes := r.snapshot(); len(flushes) >= n {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return errors.New("no keepalive")
}

func newStreamRecorder() *streamRecorder {
	return &streamRecorder{header: http.Header{}}
}

func setBuildKeepalive(t *testing.T, d time.Duration) {
	orig := *k8s.BuildKeepaliveForTest
	*k8s.BuildKeepaliveForTest = d
	t.Cleanup(func() { *k8s.BuildKeepaliveForTest = orig })
}

func buildArchiveNames(data []byte) ([]string, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	var names []string
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			return names, err
		}
		names = append(names, h.Name)
	}
}

func requireNoTempDir(t *testing.T, args []string) {
	require.Equal(t, "--tmpdir", args[0])
	_, err := os.Stat(args[1])
	require.True(t, os.IsNotExist(err), "temp dir %s left behind", args[1])
}

func TestWithKeepaliveWaitsForBeat(t *testing.T) {
	setBuildKeepalive(t, time.Millisecond)

	entered := make(chan struct{})
	release := make(chan struct{})
	returned := make(chan error, 1)

	go func() {
		var once sync.Once
		returned <- k8s.WithKeepaliveForTest(context.Background(), func() error {
			once.Do(func() { close(entered) })
			<-release
			return nil
		}, func(context.Context) error {
			<-entered
			return nil
		})
	}()

	<-entered
	select {
	case <-returned:
		t.Fatal("returned while a beat was still writing")
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	require.NoError(t, <-returned)
}

func TestBuildExportKeepalive(t *testing.T) {
	setBuildKeepalive(t, 5*time.Millisecond)
	w := newStreamRecorder()

	var early []string
	testBuildExport(t, func(dst string) ([]byte, error) {
		if strings.HasSuffix(dst, "/web.BUILD1.tar") {
			if err := w.waitFlushes(3); err != nil {
				return nil, err
			}
			_, body, _ := w.snapshot()
			early, _ = buildArchiveNames(body)
		}
		return nil, os.WriteFile(dst, []byte("x"), 0600)
	}, func(p *k8s.Provider, _ func() [][]string) {
		require.NoError(t, p.BuildExport("app1", "build1", w))

		codes, body, flushes := w.snapshot()
		require.Equal(t, []int{http.StatusOK}, codes)
		require.Equal(t, []string{"build.json"}, early)
		for i := 1; i < len(flushes); i++ {
			require.Greater(t, flushes[i], flushes[i-1])
		}

		names, err := buildArchiveNames(body)
		require.Equal(t, io.EOF, err)
		require.Equal(t, []string{"build.json", "", "web.BUILD1.tar", "worker.BUILD1.tar"}, names)
	})
}

func TestBuildExportFast(t *testing.T) {
	w := newStreamRecorder()

	testBuildExport(t, func(dst string) ([]byte, error) {
		return nil, os.WriteFile(dst, []byte("x"), 0600)
	}, func(p *k8s.Provider, _ func() [][]string) {
		require.NoError(t, p.BuildExport("app1", "build1", w))

		codes, _, flushes := w.snapshot()
		require.Equal(t, []int{http.StatusOK}, codes)
		require.Empty(t, flushes)
	})
}

func TestBuildExportCopyFailureAfterStart(t *testing.T) {
	setBuildKeepalive(t, 5*time.Millisecond)
	w := newStreamRecorder()

	testBuildExport(t, func(dst string) ([]byte, error) {
		if strings.HasSuffix(dst, "/worker.BUILD1.tar") {
			return []byte("manifest unknown"), errors.New("exit status 1")
		}
		if err := w.waitFlushes(1); err != nil {
			return nil, err
		}
		return nil, os.WriteFile(dst, []byte("x"), 0600)
	}, func(p *k8s.Provider, calls func() [][]string) {
		err := p.BuildExport("app1", "build1", w)
		require.ErrorContains(t, err, "failed to export image for service worker - exit status 1\nmanifest unknown")

		_, body, _ := w.snapshot()
		names, err := buildArchiveNames(body)
		require.Equal(t, io.ErrUnexpectedEOF, err)
		require.Equal(t, []string{"build.json"}, names)
		requireNoTempDir(t, calls()[0])
	})
}

// clientGone ends the client's side of w and expects ctx to end with it.
func clientGone(ctx context.Context, t *testing.T, w *streamRecorder, cancel func()) ([]byte, error) {
	if cancel != nil {
		cancel()
	} else {
		w.mu.Lock()
		w.broken = true
		w.mu.Unlock()
	}

	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Error("copy not cancelled")
	}

	return nil, errors.New("signal: killed")
}

func TestBuildExportClientGone(t *testing.T) {
	setBuildKeepalive(t, 5*time.Millisecond)

	for _, disconnect := range []bool{true, false} {
		w := newStreamRecorder()

		testBuildExport(t, nil, func(p *k8s.Provider, _ func() [][]string) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			want := context.Canceled
			gone := cancel
			if !disconnect {
				want, gone = errClientGone, nil
			}

			var calls [][]string
			*k8s.SkopeoExecForTest = func(ctx context.Context, _ string, args ...string) ([]byte, error) {
				calls = append(calls, args)
				return clientGone(ctx, t, w, gone)
			}

			pc, ok := p.WithContext(ctx).(*k8s.Provider)
			require.True(t, ok)
			require.ErrorIs(t, pc.BuildExport("app1", "build1", w), want)
			require.Len(t, calls, 1)
			requireNoTempDir(t, calls[0])
		})
	}
}

type importStream struct {
	io.Reader
	*streamRecorder
}

func testBuildImport(t *testing.T, stub func(ctx context.Context, _ string, args ...string) ([]byte, error), fn func(*k8s.Provider, *bytes.Buffer)) {
	orig := *k8s.SkopeoExecForTest
	t.Cleanup(func() { *k8s.SkopeoExecForTest = orig })
	*k8s.SkopeoExecForTest = stub

	bjson, err := json.Marshal(structs.Build{Id: "BUILD1", Description: "desc", Manifest: "services:\n  web:\n    port: 5000\n"})
	require.NoError(t, err)

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range []struct {
		name string
		data []byte
	}{{"build.json", bjson}, {"web.BUILD1.tar", []byte("web")}, {"worker.BUILD1.tar", []byte("worker")}} {
		require.NoError(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: e.name, Mode: 0600, Size: int64(len(e.data))}))
		_, err := tw.Write(e.data)
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	buf.Write(make([]byte, 64*1024))

	testProvider(t, func(p *k8s.Provider) {
		aa, ok := p.Atom.(*atom.MockInterface)
		require.True(t, ok)
		aa.On("Status", "rack1-app1", "app").Return("Running", "R1234567", nil).Maybe()
		require.NoError(t, appCreate(p.Cluster, "rack1", "app1"))
		fn(p, &buf)
	})
}

func TestBuildImportKeepalive(t *testing.T) {
	setBuildKeepalive(t, 5*time.Millisecond)
	w := newStreamRecorder()

	var data *bytes.Buffer
	var calls [][]string
	testBuildImport(t, func(_ context.Context, _ string, args ...string) ([]byte, error) {
		calls = append(calls, args)
		if len(calls) > 1 {
			return nil, nil
		}
		if data.Len() > 0 {
			return nil, errors.New("upload not read to the end")
		}
		return nil, w.waitFlushes(3)
	}, func(p *k8s.Provider, buf *bytes.Buffer) {
		data = buf

		b, err := p.BuildImport("app1", importStream{buf, w})
		require.NoError(t, err)
		require.Equal(t, "complete", b.Status)
		require.NotEmpty(t, b.Release)

		codes, body, flushes := w.snapshot()
		require.Equal(t, []int{http.StatusOK}, codes)
		require.Equal(t, "application/json", w.header.Get("Content-Type"))
		require.Equal(t, strings.Repeat(" ", len(flushes)), string(body))

		require.Len(t, calls, 2)
		for _, args := range calls {
			require.Equal(t, "--tmpdir", args[0])
			require.Equal(t, []string{"copy", "--all", "--dest-creds", "un1:pw1"}, args[2:6])
			svc := "web"
			if strings.Contains(args[6], "worker") {
				svc = "worker"
			}
			require.Equal(t, "oci-archive:"+args[1]+"/"+svc+".BUILD1.tar", args[6])
			require.Equal(t, "docker://repo1:"+svc+"."+b.Id, args[7])
		}
		requireNoTempDir(t, calls[0])
	})
}

func TestBuildImportFast(t *testing.T) {
	w := newStreamRecorder()

	testBuildImport(t, func(context.Context, string, ...string) ([]byte, error) {
		return nil, nil
	}, func(p *k8s.Provider, buf *bytes.Buffer) {
		_, err := p.BuildImport("app1", importStream{buf, w})
		require.NoError(t, err)

		codes, body, _ := w.snapshot()
		require.Empty(t, codes)
		require.Empty(t, body)
	})
}

func TestBuildImportClientGone(t *testing.T) {
	setBuildKeepalive(t, 5*time.Millisecond)

	for _, disconnect := range []bool{true, false} {
		w := newStreamRecorder()
		ctx, cancel := context.WithCancel(context.Background())

		want := context.Canceled
		gone := cancel
		if !disconnect {
			want, gone = errClientGone, nil
		}

		var calls [][]string
		testBuildImport(t, func(ctx context.Context, _ string, args ...string) ([]byte, error) {
			calls = append(calls, args)
			return clientGone(ctx, t, w, gone)
		}, func(p *k8s.Provider, buf *bytes.Buffer) {
			pc, ok := p.WithContext(ctx).(*k8s.Provider)
			require.True(t, ok)
			_, err := pc.BuildImport("app1", importStream{buf, w})
			require.ErrorIs(t, err, want)
			require.Len(t, calls, 1)
			requireNoTempDir(t, calls[0])

			bs, err := p.Convox.ConvoxV1().Builds("rack1-app1").List(am.ListOptions{})
			require.NoError(t, err)
			require.Empty(t, bs.Items)
			rs, err := p.Convox.ConvoxV1().Releases("rack1-app1").List(am.ListOptions{})
			require.NoError(t, err)
			require.Empty(t, rs.Items)
		})
		cancel()
	}
}
