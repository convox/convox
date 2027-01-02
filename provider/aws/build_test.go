package aws_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	awssdk "github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/s3"
	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/aws"
	"github.com/convox/convox/provider/k8s"
	ca "github.com/convox/convox/provider/k8s/pkg/apis/convox/v1"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// bucketServer answers GetObject and PutObject from a map of request paths.
func bucketServer(t *testing.T, objects map[string]string) *s3.S3 {
	t.Helper()

	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		if r.Method == http.MethodPut {
			data, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = string(data)
			return
		}

		data, ok := objects[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "<Error><Code>NoSuchKey</Code></Error>")
			return
		}
		_, _ = io.WriteString(w, data)
	}))
	t.Cleanup(srv.Close)

	sess, err := session.NewSession(&awssdk.Config{
		Credentials:      credentials.NewStaticCredentials("key", "secret", ""),
		Endpoint:         awssdk.String(srv.URL),
		Region:           awssdk.String("us-east-1"),
		S3ForcePathStyle: awssdk.Bool(true),
	})
	require.NoError(t, err)

	return s3.New(sess)
}

func TestBuildCopyKeepsLogsInBucket(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nfor dst; do :; done\ncase $dst in oci-archive:*) echo image > \"${dst#oci-archive:}\";; esac\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "skopeo"), []byte(script), 0700)) //nolint:gosec // the fake binary has to be executable
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMPDIR", "/tmp")

	for name, tid := range map[string]string{"NoTenant": "", "Tenant": "t1"} {
		t.Run(name, func(t *testing.T) {
			testProvider(t, func(p *aws.Provider) {
				prefix := ""
				if tid != "" {
					prefix = tid + "-"
					kp, ok := p.Provider.WithContext(context.WithValue(context.Background(), structs.ConvoxTIDCtxKey, tid)).(*k8s.Provider)
					require.True(t, ok)
					p.Provider = kp
				}

				objects := map[string]string{"/bucket1/" + prefix + "app1/build/BUILD1/logs": "line1\nline2\n"}
				p.S3 = bucketServer(t, objects)
				p.Storage = t.TempDir()

				aa, ok := p.Atom.(*atom.MockInterface)
				require.True(t, ok)
				aa.On("Status", mock.Anything, "app").Return("Running", "R1", nil).Maybe()

				require.NoError(t, appCreate(p.Cluster, "rack1", prefix+"app1"))
				require.NoError(t, appCreate(p.Cluster, "rack1", prefix+"app2"))
				_, err := p.Convox.ConvoxV1().Releases(p.AppNamespace("app1")).Create(&ca.Release{
					ObjectMeta: am.ObjectMeta{Name: "release1", Labels: map[string]string{"app": "app1"}},
					Spec:       ca.ReleaseSpec{Build: "build1", Created: "20200101.000000.000000000"},
				})
				require.NoError(t, err)
				_, err = p.Convox.ConvoxV1().Builds(p.AppNamespace("app1")).Create(&ca.Build{
					ObjectMeta: am.ObjectMeta{Name: "build1", Labels: map[string]string{"app": "app1"}},
					Spec: ca.BuildSpec{
						Ended:    "20200101.000000.000000000",
						Logs:     "object://app1/build/BUILD1/logs",
						Manifest: "services:\n  web:\n    port: 5000\n",
						Release:  "release1",
						Started:  "20200101.000000.000000000",
						Status:   "complete",
					},
				})
				require.NoError(t, err)

				var buf bytes.Buffer
				require.NoError(t, p.BuildExport("app1", "build1", &buf))

				b, err := p.BuildImport("app2", &buf)
				require.NoError(t, err)
				require.Equal(t, "object://app2/build/"+b.Id+"/logs", b.Logs)
				require.Equal(t, "line1\nline2\n", objects["/bucket1/"+prefix+"app2/build/"+b.Id+"/logs"])

				r, err := p.BuildLogs("app2", b.Id, structs.LogsOptions{})
				require.NoError(t, err)
				defer r.Close()
				data, err := io.ReadAll(r)
				require.NoError(t, err)
				require.Equal(t, "line1\nline2\n", string(data))

				entries, err := os.ReadDir(p.Storage)
				require.NoError(t, err)
				require.Empty(t, entries)
			})
		})
	}
}
