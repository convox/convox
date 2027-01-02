package api_test

import (
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdsdk"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestProcessRunFromMachine(t *testing.T) {
	const sandboxErr = "sandboxes on this rack are created through the Console"

	for name, tc := range map[string]struct {
		headers stdsdk.Headers
		err     string
	}{
		"RuntimeClass":     {stdsdk.Headers{"Runtime-Class": "gvisor"}, "Runtime-Class is not available on this rack"},
		"VolumeClaims":     {stdsdk.Headers{"Volume-Claims": "sbx-1:/home/sandbox:3"}, "Volume-Claims is not available on this rack"},
		"NetworkEgress":    {stdsdk.Headers{"Network-Egress": "block-all"}, "Network-Egress is not available on this rack"},
		"EphemeralStorage": {stdsdk.Headers{"Ephemeral-Storage": "1024"}, "Ephemeral-Storage is not available on this rack"},
		"Tolerations":      {stdsdk.Headers{"Run-Tolerations": "pool=sandbox:NoSchedule"}, "Run-Tolerations is not available on this rack"},
		"SystemCritical":   {stdsdk.Headers{"System-Critical": "true"}, "System-Critical is not available on this rack"},
		"Volumes":          {stdsdk.Headers{"Volumes": "/var/run/docker.sock=/var/run/docker.sock"}, "Volumes is not available on this rack"},
		"SandboxLabel":     {stdsdk.Headers{"Run-Labels": "convox.com/sandbox=true"}, sandboxErr},
		"SandboxIDLabel":   {stdsdk.Headers{"Run-Labels": "team=x, convox.com/sandbox-id=sbx-1"}, sandboxErr},
		"OtherLabel":       {stdsdk.Headers{"Run-Labels": "team=x,note=convox.com/sandbox"}, ""},
		"Resources":        {stdsdk.Headers{"Cpu": "256", "Memory": "512"}, ""},
		"Empty":            {stdsdk.Headers{"Runtime-Class": "", "Run-Labels": ""}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			run := func(mid, want string) {
				testServer(t, func(c *stdsdk.Client, p *structs.MockProvider) {
					a := fxApp
					p.On("AppGet", "app1").Return(&a, nil)
					headers := stdsdk.Headers{}
					for k, v := range tc.headers {
						headers[k] = v
					}
					if mid != "" {
						headers["X-Convox-MID"] = mid
					}
					if want == "" {
						p.On("ProcessRun", "app1", "web", mock.Anything).Return(&structs.Process{Id: "pid1"}, nil)
					}

					var ps structs.Process
					err := c.Post("/apps/app1/services/web/processes", stdsdk.RequestOptions{Headers: headers}, &ps)
					if want != "" {
						require.EqualError(t, err, want)
						p.AssertNotCalled(t, "ProcessRun", mock.Anything, mock.Anything, mock.Anything)
						return
					}
					require.NoError(t, err)
					require.Equal(t, "pid1", ps.Id)
				})
			}

			run("m1", tc.err)
			run("", "")
		})
	}
}
