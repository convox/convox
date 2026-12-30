package cli_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	mockstdcli "github.com/convox/convox/pkg/mock/stdcli"
	"github.com/stretchr/testify/require"
)

const testRackState = `{"version":4,"serial":7,"outputs":{},"resources":[]}`

func testMoveConsole(t *testing.T, e *cli.Engine, state []byte, deleteStatus int) *[]string {
	t.Helper()

	writes := &[]string{}

	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			*writes = append(*writes, r.Method+" "+r.URL.Path)
		}

		switch {
		case r.Method == http.MethodDelete && deleteStatus != http.StatusOK:
			w.WriteHeader(deleteStatus)
			fmt.Fprint(w, `{"error":"no write access"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/racks":
			fmt.Fprint(w, `[{"name":"dev1","organization":{"name":"acme"},"provider":"local","status":"running"}]`)
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"deletable":  true,
				"name":       "dev1",
				"parameters": map[string]string{"name": "dev1", "release": "3.26.2"},
				"provider":   "local",
				"state":      state,
			})
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	t.Cleanup(ts.Close)

	tsu, err := url.Parse(ts.URL)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(e.Settings, "console"), []byte(tsu.Host), 0600))

	me := &mockstdcli.Executor{}
	me.On("Execute", "terraform", "version").Return([]byte{}, nil)
	me.On("Execute", "terraform", "output", "-json").Return([]byte(`{"api":{"value":"https://host1"},"provider":{"value":"local"}}`), nil)
	e.Executor = me

	recordTerraform(t)

	return writes
}

func testExistingRack(t *testing.T, e *cli.Engine) string {
	t.Helper()

	dir := filepath.Join(e.Settings, "racks", "dev1")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.tf"), nil, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "terraform.tfstate"), []byte("existing"), 0600))

	return filepath.Join(dir, "terraform.tfstate")
}

func TestRackMvFromConsole(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		writes := testMoveConsole(t, e, []byte(testRackState), http.StatusOK)

		res, err := testExecute(e, "rack mv acme/dev1 dev1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code, res.Stderr)
		res.RequireStdout(t, []string{"moving rack acme/dev1 to dev1... OK"})

		data, err := os.ReadFile(filepath.Join(e.Settings, "racks", "dev1", "terraform.tfstate"))
		require.NoError(t, err)
		require.Equal(t, testRackState, string(data))
		require.Equal(t, []string{"DELETE /racks/acme/dev1"}, *writes)
	})
}

func TestRackMvToConsole(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		writes := testMoveConsole(t, e, nil, http.StatusOK)
		dir := filepath.Dir(testExistingRack(t, e))

		res, err := testExecute(e, "rack mv dev1 acme/dev1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code, res.Stderr)
		res.RequireStdout(t, []string{
			"moving rack dev1 to acme/dev1... OK",
			"Log in to the Console and attach a runtime integration to the rack",
		})

		require.NoDirExists(t, dir)
		require.Equal(t, []string{"POST /racks"}, *writes)
	})
}

func TestRackMvWithoutState(t *testing.T) {
	for name, state := range map[string][]byte{"no write access": []byte("{}"), "no state stored": nil} {
		for _, to := range []string{"dev1", "other/dev1"} {
			t.Run(name+" to "+to, func(t *testing.T) {
				testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
					writes := testMoveConsole(t, e, state, http.StatusOK)

					res, err := testExecute(e, "rack mv acme/dev1 "+to, nil)
					require.NoError(t, err)
					require.Equal(t, 1, res.Code)
					res.RequireStderr(t, []string{"ERROR: rack acme/dev1 has no terraform state to move; a rack in the Console must be a V3 rack you have write access to"})

					require.NoDirExists(t, filepath.Join(e.Settings, "racks", "dev1"))
					require.Empty(t, *writes)
				})
			})
		}
	}
}

func TestRackMvDeleteFails(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		testMoveConsole(t, e, []byte(testRackState), http.StatusUnauthorized)

		res, err := testExecute(e, "rack mv acme/dev1 dev1", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: rack dev1 was created but acme/dev1 could not be removed: no write access"})

		require.FileExists(t, filepath.Join(e.Settings, "racks", "dev1", "terraform.tfstate"))
	})
}

func TestRackCreateKeepsExistingRack(t *testing.T) {
	for _, cmd := range []string{
		"rack mv acme/dev1 dev1",
		"rack mv dev1 dev1",
		"rack install local dev1 --prepare --version 3.26.2",
	} {
		t.Run(cmd, func(t *testing.T) {
			testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
				writes := testMoveConsole(t, e, []byte(testRackState), http.StatusOK)
				state := testExistingRack(t, e)

				res, err := testExecute(e, cmd, nil)
				require.NoError(t, err)
				require.Equal(t, 1, res.Code)
				res.RequireStderr(t, []string{"ERROR: rack name in use: dev1"})

				data, err := os.ReadFile(state)
				require.NoError(t, err)
				require.Equal(t, "existing", string(data))
				require.Empty(t, *writes)
			})
		})
	}
}

func TestRackCreateKeepsDanglingLink(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		testMoveConsole(t, e, nil, http.StatusOK)

		link := filepath.Join(e.Settings, "racks", "dev1")
		require.NoError(t, os.MkdirAll(filepath.Dir(link), 0700))
		require.NoError(t, os.Symlink(filepath.Join(e.Settings, "unmounted"), link))

		res, err := testExecute(e, "rack install local dev1 --prepare --version 3.26.2", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: rack name in use: dev1"})

		_, err = os.Lstat(link)
		require.NoError(t, err)
	})
}
