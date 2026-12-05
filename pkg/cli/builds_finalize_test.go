package cli_test

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestBuildFailedFinalizeLogs(t *testing.T) {
	cases := []struct {
		name   string
		live   string
		logs   string
		reason string
		reread string
		stdout []string
		stderr string
	}{
		{
			name:   "cancelled-without-stored-logs",
			live:   "waiting for build pod to be scheduled...\n",
			reason: "cancelled by someone",
			reread: "ERROR: unable to read logs for build: build1\n",
			stdout: []string{"waiting for build pod to be scheduled..."},
			stderr: "ERROR: build failed: cancelled by someone",
		},
		{
			name:   "stop-line-without-stored-logs",
			reason: "task stopped",
			reread: "build task stopped: task stopped\n",
			stdout: []string{"build task stopped: task stopped"},
			stderr: "ERROR: build failed: task stopped",
		},
		{
			name:   "stored-log-starting-with-error",
			logs:   "object://app1/build/build1/logs",
			reread: "ERROR: no such file: convox.yml\n",
			stdout: []string{"ERROR: no such file: convox.yml"},
			stderr: "ERROR: build failed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
				failed := fxBuild()
				failed.Status = "failed"
				failed.Logs = tc.logs
				failed.Reason = tc.reason

				i.On("AppGet", "app1").Return(fxApp(), nil).Once()
				i.On("ReleaseList", "app1", structs.ReleaseListOptions{Limit: options.Int(1)}).Return(structs.Releases{*fxRelease()}, nil).Once()
				i.On("SystemGet").Return(fxSystem(), nil)
				i.On("ObjectStore", "app1", mock.AnythingOfType("string"), mock.Anything, structs.ObjectStoreOptions{}).Return(&fxObject, nil)
				i.On("BuildCreate", "app1", "object://test", structs.BuildCreateOptions{Description: options.String("foo")}).Return(fxBuild(), nil)
				i.On("BuildLogs", "app1", "build1", structs.LogsOptions{}).Return(io.NopCloser(strings.NewReader(tc.live)), nil).Once()
				i.On("BuildGet", "app1", "build1").Return(failed, nil)
				i.On("BuildLogs", "app1", "build1", structs.LogsOptions{}).Return(io.NopCloser(strings.NewReader(tc.reread)), nil)

				res, err := testExecute(e, "build ./testdata/httpd -a app1 -d foo", nil)
				require.NoError(t, err)
				require.Equal(t, 1, res.Code)
				res.RequireStdout(t, append([]string{
					"Packaging source... OK",
					"Uploading source... OK",
					"Starting build... OK",
				}, tc.stdout...))
				res.RequireStderr(t, []string{tc.stderr})
			})
		})
	}
}
