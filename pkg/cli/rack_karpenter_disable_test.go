package cli_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

func TestRackParamsSetKarpenterDisable(t *testing.T) {
	on := map[string]string{"karpenter_auth_mode": "true", "karpenter_enabled": "true"}
	off := map[string]string{"karpenter_auth_mode": "true", "karpenter_enabled": "false"}

	warning := "WARNING: turning Karpenter off takes its nodes away from the rack. Sandboxes, builds, timer runs and one-off processes on them are lost. Services move to the node groups, and one that fits none of them stays pending. Wait for the update to complete, then run 'convox rack karpenter cleanup': EC2 instances left behind, and the containers on them, keep running until you do."

	for _, tt := range []struct {
		name   string
		stored map[string]string
		args   string
		status int
		stdout string
		stderr []string
	}{
		{"turned off", on, "karpenter_enabled=false", 200, "Updating parameters... OK", []string{warning}},
		{"turned off and the update fails", on, "karpenter_enabled=false", 500, "Updating parameters... ", []string{"ERROR: err1"}},
		{"already off", off, "karpenter_enabled=false", 200, "Updating parameters... OK", []string{""}},
		{"never on", map[string]string{}, "karpenter_enabled=false", 200, "Updating parameters... OK", []string{""}},
		{"stays on", on, "karpenter_enabled=true", 200, "Updating parameters... OK", []string{""}},
		{"other parameter", on, "node_disk=50", 200, "Updating parameters... OK", []string{""}},
		{"refused", on, "karpenter_enabled=false karpenter_auth_mode=false", 200, "Updating parameters... ", []string{"ERROR: karpenter_auth_mode cannot be disabled once enabled (AWS EKS access config migration is one-way)"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testClient(t, func(e *cli.Engine, _ *mocksdk.Interface) {
				stored, err := json.Marshal(tt.stored)
				require.NoError(t, err)

				r := mux.NewRouter()
				r.HandleFunc("/racks", func(w http.ResponseWriter, _ *http.Request) {
					fmt.Fprint(w, `[{"name":"rack1","organization":{"name":"org1"},"provider":"aws","status":"running"}]`)
				}).Methods("GET")
				r.HandleFunc("/racks/org1/rack1", func(w http.ResponseWriter, _ *http.Request) {
					fmt.Fprintf(w, `{"name":"rack1","state":"e30=","version":"3.26.3","parameters":%s}`, stored)
				}).Methods("GET")
				r.HandleFunc("/racks/org1/rack1", func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(tt.status)
					fmt.Fprint(w, "err1")
				}).Methods("PUT")

				ts := httptest.NewTLSServer(r)
				defer ts.Close()

				require.NoError(t, os.WriteFile(filepath.Join(e.Settings, "console"), []byte(strings.TrimPrefix(ts.URL, "https://")), 0600))
				require.NoError(t, os.WriteFile(filepath.Join(e.Settings, "current"), []byte(`{"type":"console","name":"org1/rack1"}`), 0600))

				res, err := testExecute(e, "rack params set "+tt.args, nil)
				require.NoError(t, err)
				res.RequireStderr(t, tt.stderr)
				res.RequireStdout(t, []string{tt.stdout})
			})
		})
	}
}
