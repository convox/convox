package cli_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdsdk"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestRackParamsSetK8sVersionPin(t *testing.T) {
	const unchecked = "WARNING: could not read the versions this rack runs, k8s_version_pin was not checked against them"

	for _, tc := range []struct {
		name    string
		args    string
		rack    string
		rackErr error
		version string
		readErr error
		noRead  bool
		set     map[string]string
		stderr  string
	}{
		{name: "running patch", args: "k8s_version_pin=1.36.4", version: "v1.36.4"},
		{name: "newer patch", args: "k8s_version_pin=1.36.10", version: "v1.36.4"},
		{name: "build suffix", args: "k8s_version_pin=1.36.4", version: "v1.36.4-hotfix.20261016"},
		{name: "release candidate", args: "k8s_version_pin=1.36.4", rack: "3.26.3-rc1", version: "v1.36.4"},
		{name: "older patch", args: "k8s_version_pin=1.36.3", version: "v1.36.4", stderr: "ERROR: param 'k8s_version_pin' cannot be below 1.36.4, the version this rack runs: AKS does not downgrade a cluster"},
		{name: "older minor", args: "k8s_version_pin=1.35.9", version: "v1.36.4", stderr: "ERROR: param 'k8s_version_pin' must be a 1.36 version, this rack runs Kubernetes 1.36.4"},
		{name: "newer minor", args: "k8s_version_pin=1.37.2", version: "v1.36.4", stderr: "ERROR: param 'k8s_version_pin' must be a 1.36 version, this rack runs Kubernetes 1.36.4"},
		{name: "older rack", args: "k8s_version_pin=1.36.4", rack: "3.26.2", noRead: true, stderr: "ERROR: param 'k8s_version_pin' requires rack version 3.26.3 or later, this rack runs 3.26.2"},
		{name: "unreachable rack", args: "k8s_version_pin=1.35.9", rackErr: errors.New("timeout"), noRead: true, set: map[string]string{"k8s_version_pin": "1.35.9"}, stderr: unchecked},
		{name: "unreadable version", args: "k8s_version_pin=1.35.9", readErr: errors.New("401"), set: map[string]string{"k8s_version_pin": "1.35.9"}, stderr: unchecked},
		{name: "empty version", args: "k8s_version_pin=1.35.9", set: map[string]string{"k8s_version_pin": "1.35.9"}, stderr: unchecked},
		{name: "force", args: "k8s_version_pin=1.35.9 --force", rack: "3.26.2", noRead: true, set: map[string]string{"k8s_version_pin": "1.35.9"}},
		{name: "clear", args: "k8s_version_pin=", rack: "3.26.2", noRead: true, set: map[string]string{"k8s_version_pin": ""}},
		{name: "other parameter", args: "idle_timeout=5", noRead: true, set: map[string]string{"idle_timeout": "5"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
				if tc.rack == "" {
					tc.rack = "3.26.3"
				}
				system := &structs.System{Name: "rack1", Provider: "azure", Status: "running", Version: tc.rack, Parameters: map[string]string{}}
				if tc.rackErr != nil {
					i.On("SystemGet").Return(system, nil).Once()
					i.On("SystemGet").Return(nil, tc.rackErr)
				} else {
					i.On("SystemGet").Return(system, nil)
				}

				if !tc.noRead {
					i.On("Get", "/kubernetes/version", stdsdk.RequestOptions{Headers: stdsdk.Headers{"Content-Type": "application/json"}}, mock.Anything).Return(func(_ string, _ stdsdk.RequestOptions, out interface{}) error {
						if tc.readErr != nil {
							return tc.readErr
						}
						return json.Unmarshal([]byte(`{"gitVersion":"`+tc.version+`"}`), out)
					})
				}

				refused := tc.stderr != "" && tc.stderr != unchecked
				if !refused {
					if tc.set == nil {
						tc.set = map[string]string{"k8s_version_pin": tc.args[len("k8s_version_pin="):]}
					}
					i.On("SystemUpdate", structs.SystemUpdateOptions{Parameters: tc.set}).Return(nil)
				}

				res, err := testExecute(e, "rack params set "+tc.args, nil)
				require.NoError(t, err)
				res.RequireStderr(t, []string{tc.stderr})
				if refused {
					require.Equal(t, 1, res.Code)
					return
				}
				require.Equal(t, 0, res.Code)
				res.RequireStdout(t, []string{"Updating parameters... OK"})
			})
		})
	}
}
