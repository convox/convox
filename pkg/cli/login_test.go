package cli_test

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/stretchr/testify/require"
)

func TestLogin(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "/auth", r.URL.Path)
			user, pass, _ := r.BasicAuth()
			require.Equal(t, "convox", user)
			require.Equal(t, "password", pass)
		}))

		tsu, err := url.Parse(ts.URL)
		require.NoError(t, err)

		res, err := testExecute(e, fmt.Sprintf("login %s -t password", tsu.Host), nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{fmt.Sprintf("Authenticating with %s... OK", tsu.Host)})

		data, err := os.ReadFile(filepath.Join(e.Settings, "auth"))
		require.NoError(t, err)
		require.Equal(t, fmt.Sprintf("{\n  \"%s\": \"password\"\n}", tsu.Host), string(data))

		data, err = os.ReadFile(filepath.Join(e.Settings, "console"))
		require.NoError(t, err)
		require.Equal(t, tsu.Host, string(data))
	})
}

func TestLoginError(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(401)
		}))

		tsu, err := url.Parse(ts.URL)
		require.NoError(t, err)

		res, err := testExecute(e, fmt.Sprintf("login %s -t password", tsu.Host), nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: invalid login"})
		res.RequireStdout(t, []string{fmt.Sprintf("Authenticating with %s... ", tsu.Host)})
	})
}

func writeSettings(t *testing.T, e *cli.Engine, settings map[string]string) {
	t.Helper()

	for name, value := range settings {
		file := filepath.Join(e.Settings, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(file), 0700))
		require.NoError(t, os.WriteFile(file, []byte(value), 0600))
	}
}

func requireSettings(t *testing.T, e *cli.Engine, settings map[string]string) {
	t.Helper()

	dir := os.DirFS(e.Settings)
	found := map[string]string{}

	err := fs.WalkDir(dir, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(dir, path)
		found[path] = string(data)
		return err
	})
	require.NoError(t, err)

	require.Equal(t, settings, found)
}

func TestLogout(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		writeSettings(t, e, map[string]string{
			"auth":                          `{"host1":"token1","host2":"token2"}`,
			"console":                       "host1",
			"current":                       `{"type":"console","name":"org/rack1"}`,
			"id":                            "id1",
			"machines":                      "[]",
			"rack-meta/rack2.json":          "{}",
			"racks/rack1/main.tf":           "",
			"racks/rack1/terraform.tfstate": "{}",
			"sandbox-ssh/id_ed25519":        "key",
			"session":                       `{"host1":"session1","host2":"session2"}`,
		})

		res, err := testExecute(e, "logout", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"Logging out of host1... OK"})

		requireSettings(t, e, map[string]string{
			"auth":                          "{\n  \"host2\": \"token2\"\n}",
			"current":                       `{"type":"console","name":"org/rack1"}`,
			"rack-meta/rack2.json":          "{}",
			"racks/rack1/main.tf":           "",
			"racks/rack1/terraform.tfstate": "{}",
			"sandbox-ssh/id_ed25519":        "key",
			"session":                       "{\n  \"host2\": \"session2\"\n}",
		})
	})
}

func TestLogoutOtherHost(t *testing.T) {
	tests := map[string]struct {
		command string
		env     string
	}{
		"argument":              {command: "logout host2"},
		"environment":           {command: "logout", env: "host2"},
		"argument over the env": {command: "logout host2", env: "host1"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
				t.Setenv("CONVOX_HOST", tt.env)

				writeSettings(t, e, map[string]string{
					"auth":     `{"host1":"token1","host2":"token2"}`,
					"console":  "host1",
					"current":  "{}",
					"id":       "id1",
					"machines": "[]",
				})

				res, err := testExecute(e, tt.command, nil)
				require.NoError(t, err)
				require.Equal(t, 0, res.Code)
				res.RequireStderr(t, []string{""})
				res.RequireStdout(t, []string{"Logging out of host2... OK"})

				requireSettings(t, e, map[string]string{
					"auth":     "{\n  \"host1\": \"token1\"\n}",
					"console":  "host1",
					"current":  "{}",
					"id":       "id1",
					"machines": "[]",
				})
			})
		})
	}
}

func TestLogoutNotLoggedIn(t *testing.T) {
	tests := map[string]struct {
		command string
		before  map[string]string
		after   map[string]string
		stdout  string
	}{
		"no current host": {
			command: "logout",
			before:  map[string]string{"auth": `{"host2":"token2"}`, "current": "{}"},
			after:   map[string]string{"auth": `{"host2":"token2"}`, "current": "{}"},
			stdout:  "no current host, use `convox logout <hostname>` to log out of a saved one",
		},
		"unknown host": {
			command: "logout host3",
			before:  map[string]string{"auth": `{"host1":"token1"}`, "console": "host1", "current": "{}"},
			after:   map[string]string{"auth": `{"host1":"token1"}`, "console": "host1", "current": "{}"},
			stdout:  "Logging out of host3... not logged in",
		},
		"auth already removed": {
			command: "logout host1",
			before:  map[string]string{"console": "host1", "current": "{}", "id": "id1"},
			after:   map[string]string{"current": "{}"},
			stdout:  "Logging out of host1... not logged in",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
				writeSettings(t, e, tt.before)

				res, err := testExecute(e, tt.command, nil)
				require.NoError(t, err)
				require.Equal(t, 0, res.Code)
				res.RequireStderr(t, []string{""})
				res.RequireStdout(t, []string{tt.stdout})

				requireSettings(t, e, tt.after)
			})
		})
	}
}

func TestLogoutMalformedAuth(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		settings := map[string]string{"auth": "{", "console": "host1", "current": "{}"}
		writeSettings(t, e, settings)

		res, err := testExecute(e, "logout", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: unexpected end of JSON input"})

		requireSettings(t, e, settings)
	})
}

func TestLogoutReadOnlyAuth(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}

	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		settings := map[string]string{"auth": `{"host1":"token1"}`, "console": "host1", "current": "{}"}
		writeSettings(t, e, settings)
		require.NoError(t, os.Chmod(filepath.Join(e.Settings, "auth"), 0400))

		res, err := testExecute(e, "logout", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStdout(t, []string{"Logging out of host1... "})

		requireSettings(t, e, settings)
	})
}
