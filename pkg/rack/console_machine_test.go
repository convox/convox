package rack

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/convox/convox/pkg/console"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdcli"
	"github.com/stretchr/testify/require"
)

func testMachines(names ...[2]string) structs.Machines {
	ms := structs.Machines{}
	for _, n := range names {
		ms = append(ms, structs.Machine{ID: "id-" + n[0] + "-" + n[1], Name: n[1], OrganizationInfo: map[string]string{"name": n[0]}})
	}
	return ms
}

func TestFindMachineId(t *testing.T) {
	acmeOld, acmeWeb, betaWeb := [2]string{"acme", "web-old"}, [2]string{"acme", "web"}, [2]string{"beta", "web"}

	for name, tt := range map[string]struct {
		machines structs.Machines
		machine  string
		want     string
		err      string
	}{
		"name inside an earlier name":      {testMachines(acmeOld, acmeWeb), "web", "id-acme-web", ""},
		"full name inside an earlier name": {testMachines(acmeOld, acmeWeb), "acme/web", "id-acme-web", ""},
		"full name of two":                 {testMachines(acmeWeb, betaWeb), "beta/web", "id-beta-web", ""},
		"same name twice":                  {testMachines(acmeWeb, betaWeb), "web", "", "multiple machines match for 'web', please be more specific (e.g. <org-name>/<machine-name>)"},
		"one partial match":                {testMachines(acmeOld, betaWeb), "old", "id-acme-web-old", ""},
		"organization":                     {testMachines(acmeOld, betaWeb), "beta", "id-beta-web", ""},
		"two partial matches":              {testMachines(acmeOld, acmeWeb), "acme", "", "multiple machines match for 'acme', please be more specific (e.g. <org-name>/<machine-name>)"},
		"no match":                         {testMachines(acmeOld), "api", "", "no machine found matching 'api'"},
	} {
		t.Run(name, func(t *testing.T) {
			id, err := findMachineId(tt.machines, tt.machine)
			require.Equal(t, tt.want, id)
			if tt.err == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, tt.err)
			}
		})
	}
}

func TestCurrentConsoleClientWithMachineSavedList(t *testing.T) {
	saved := testMachines([2]string{"acme", "web-old"}, [2]string{"acme", "api"})
	current := testMachines([2]string{"acme", "web-old"}, [2]string{"acme", "api"}, [2]string{"acme", "web"}, [2]string{"beta", "api"})

	for name, tt := range map[string]struct {
		machine  string
		want     string
		err      string
		requests int
	}{
		"full name":                    {"acme/api", "id-acme-api", "", 0},
		"created since":                {"web", "id-acme-web", "", 1},
		"full name created since":      {"acme/web", "id-acme-web", "", 1},
		"partial":                      {"old", "id-acme-web-old", "", 1},
		"name taken twice by now":      {"api", "", "multiple machines match for 'api', please be more specific (e.g. <org-name>/<machine-name>)", 1},
		"not in either list":           {"db", "", "no machine found matching 'db'", 1},
		"full name not in either list": {"beta/db", "", "no machine found matching 'beta/db'", 1},
	} {
		t.Run(name, func(t *testing.T) {
			requests := 0
			ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/machines" {
					requests++
				}
				_ = json.NewEncoder(w).Encode(current)
			}))
			defer ts.Close()

			tsu, err := url.Parse(ts.URL)
			require.NoError(t, err)

			t.Setenv("CONVOX_HOST", tsu.Host)
			t.Setenv("CONVOX_PASSWORD", "password")

			e := stdcli.New("convox", "test")
			e.Settings = t.TempDir()

			data, err := json.Marshal(saved)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(e.Settings, "machines"), data, 0600))

			var cc *console.Client
			var cerr error
			e.Command("machine", "", func(c *stdcli.Context) error {
				cc, cerr = CurrentConsoleClientWithMachine(c, tt.machine)
				return nil
			}, stdcli.CommandOptions{})
			require.Equal(t, 0, e.Execute([]string{"machine"}))

			if tt.err == "" {
				require.NoError(t, cerr)
				require.Equal(t, tt.want, cc.MachineID)
			} else {
				require.EqualError(t, cerr, tt.err)
			}
			require.Equal(t, tt.requests, requests)
		})
	}
}
