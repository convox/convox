package rack

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdcli"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	migrationNoticeServing  = "NOTICE: router_migration=complete was applied as auto: Envoy Gateway does not serve every router Service yet. nginx stays installed; set router_migration=complete again once convox rack shows Router Type envoy-gateway (nginx standby)\n"
	migrationNoticeAnswer   = "NOTICE: router_migration=complete was applied as auto: the rack API did not answer. nginx stays installed; set router_migration=complete again once convox rack shows Router Type envoy-gateway (nginx standby)\n"
	migrationNoticeEndpoint = "NOTICE: router_migration=complete was applied as auto: the rack has no API endpoint yet. nginx stays installed; set router_migration=complete again once convox rack shows Router Type envoy-gateway (nginx standby)\n"
)

type routerExecutor struct {
	output   []byte
	err      error
	executed [][]string
}

func (e *routerExecutor) Execute(_ string, args ...string) ([]byte, error) {
	e.executed = append(e.executed, args)

	if strings.Join(args, " ") == "output -json" {
		return e.output, e.err
	}

	return nil, nil
}

func (*routerExecutor) Run(io.Writer, string, ...string) error { return nil }

func (*routerExecutor) Terminal(string, ...string) error { return nil }

func (e *routerExecutor) count(args ...string) int {
	n := 0
	for _, a := range e.executed {
		if strings.Join(a, " ") == strings.Join(args, " ") {
			n++
		}
	}
	return n
}

func runWithRouterExecutor(t *testing.T, root string, ex *routerExecutor, fn func(c *stdcli.Context) error) (string, [][]string, error) {
	t.Helper()

	e := stdcli.New("convox", "test")
	e.Settings = root
	e.Executor = ex

	tf := &recordedTerraform{}
	stubTerraform(t, func(_, _ io.Writer, args ...string) error { return tf.Terminal("terraform", args...) })

	var ferr error
	e.Command("rt", "router-test handler", func(c *stdcli.Context) error {
		ferr = fn(c)
		return nil
	}, stdcli.CommandOptions{})

	origStderr := os.Stderr
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stderr = w

	done := make(chan string)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()

	e.Execute([]string{"rt"})
	os.Stderr = origStderr
	require.NoError(t, w.Close())

	return <-done, tf.calls, ferr
}

func blockingRackServer(t *testing.T, hits *int32) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(hits, 1)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)

	return srv
}

func TestReconcileRouterMigration(t *testing.T) {
	serving := &structs.SystemRouter{Type: "envoy-gateway", Migration: "complete", Gateways: routerGateways("public", "envoy-gateway", "internal", "envoy-gateway")}
	building := &structs.SystemRouter{Type: "envoy-gateway", Migration: "complete", Gateways: routerGateways("public", "envoy-gateway", "internal", "nginx")}

	for _, tt := range []struct {
		name       string
		routerType string
		migration  string
		router     *structs.SystemRouter
		closed     bool
		blocking   bool
		stored     string
		notice     string
		hits       int32
	}{
		{name: "serving", routerType: "envoy-gateway", migration: "complete", router: serving, stored: "complete", hits: 1},
		{name: "building", routerType: "envoy-gateway", migration: "complete", router: building, stored: "auto", notice: migrationNoticeServing, hits: 1},
		{name: "no router", routerType: "envoy-gateway", migration: "complete", stored: "auto", notice: migrationNoticeServing, hits: 1},
		{name: "closed", routerType: "envoy-gateway", migration: "complete", router: serving, closed: true, stored: "auto", notice: migrationNoticeAnswer},
		{name: "timeout", routerType: "envoy-gateway", migration: "complete", blocking: true, stored: "auto", notice: migrationNoticeAnswer, hits: 1},
		{name: "spaces and case", routerType: " Envoy-Gateway ", migration: " Complete ", router: building, stored: "auto", notice: migrationNoticeServing, hits: 1},
		{name: "upper case serving", routerType: "ENVOY-GATEWAY", migration: "COMPLETE", router: serving, stored: "COMPLETE", hits: 1},
		{name: "auto", routerType: "envoy-gateway", migration: "auto", router: serving, stored: "auto"},
		{name: "nginx", routerType: "nginx", migration: "complete", router: serving, stored: "complete"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.blocking {
				prev := rackRouterTimeout
				rackRouterTimeout = 50 * time.Millisecond
				t.Cleanup(func() { rackRouterTimeout = prev })
			}

			root := t.TempDir()
			f := &reconcileFixture{
				rackName:   "myrack",
				moduleVars: []string{"name", "release", "router_type", "router_migration"},
				vars:       map[string]string{"name": "myrack", "release": "3.26.3", "router_type": tt.routerType, "router_migration": tt.migration},
			}
			f.setup(t, root)

			var hits int32
			var srv *httptest.Server
			if tt.blocking {
				srv = blockingRackServer(t, &hits)
			} else {
				srv = routerRackServer(t, tt.router, &hits)
			}
			if tt.closed {
				srv.Close()
			}

			var notice string
			withTerraform(t, root, f.rackName, func(t *testing.T, tf Terraform) {
				tf.endpoint = srv.URL

				var err error
				notice, err = tf.reconcileRouterMigration("3.26.3")
				require.NoError(t, err)
			})

			assert.Equal(t, tt.stored, f.readVars(t)["router_migration"])
			if tt.blocking {
				assert.LessOrEqual(t, atomic.LoadInt32(&hits), tt.hits)
			} else {
				assert.Equal(t, tt.hits, atomic.LoadInt32(&hits))
			}
			assert.Equal(t, tt.notice, notice)

			main, err := os.ReadFile(filepath.Join(f.rackDir, "main.tf"))
			require.NoError(t, err)
			if tt.notice != "" {
				assert.Contains(t, string(main), `router_migration = "auto"`)
			} else {
				assert.Empty(t, string(main))
			}
		})
	}
}

func TestInstallTerraformRouterMigration(t *testing.T) {
	serving := &structs.SystemRouter{Type: "envoy-gateway", Migration: "complete", Gateways: routerGateways("public", "envoy-gateway", "internal", "envoy-gateway")}
	building := &structs.SystemRouter{Type: "envoy-gateway", Migration: "complete", Gateways: routerGateways("public", "envoy-gateway", "internal", "nginx")}

	apiOutput := func(url string) []byte {
		return []byte(fmt.Sprintf(`{"api":{"sensitive":true,"type":"string","value":%q}}`, url))
	}

	for _, tt := range []struct {
		name   string
		router *structs.SystemRouter
		server bool
		output func(url string) []byte
		err    error
		stored string
		notice string
	}{
		{name: "serving", router: serving, server: true, output: apiOutput, stored: "complete"},
		{name: "building", router: building, server: true, output: apiOutput, stored: "auto", notice: migrationNoticeServing},
		{name: "no state", output: func(string) []byte { return []byte(`{}`) }, stored: "auto", notice: migrationNoticeEndpoint},
		{name: "output fails", err: fmt.Errorf("exit status 1"), stored: "auto", notice: migrationNoticeEndpoint},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()

			var hits int32
			url := ""
			if tt.server {
				url = routerRackServer(t, tt.router, &hits).URL
			}

			ex := &routerExecutor{err: tt.err}
			if tt.output != nil {
				ex.output = tt.output(url)
			}

			stderr, calls, err := runWithRouterExecutor(t, root, ex, func(c *stdcli.Context) error {
				return InstallTerraform(c, "metal", "myrack", "3.26.3", map[string]string{"router_type": "envoy-gateway", "router_migration": "complete"})
			})

			require.NoError(t, err)
			assert.Equal(t, [][]string{initArgs, applyArgs}, calls)
			assert.Equal(t, 1, ex.count("output", "-json"))
			assert.Equal(t, "terraform init\nterraform apply\n"+tt.notice, stderr)

			f := &reconcileFixture{rackDir: filepath.Join(root, "racks", "myrack")}
			assert.Equal(t, tt.stored, f.readVars(t)["router_migration"])
			if tt.server {
				assert.Equal(t, int32(1), atomic.LoadInt32(&hits))
			}
		})
	}
}

func TestInstallTerraformWithoutRouterParams(t *testing.T) {
	root := t.TempDir()

	var hits int32
	srv := routerRackServer(t, nil, &hits)

	ex := &routerExecutor{output: []byte(fmt.Sprintf(`{"api":{"sensitive":true,"type":"string","value":%q}}`, srv.URL))}

	stderr, calls, err := runWithRouterExecutor(t, root, ex, func(c *stdcli.Context) error {
		return InstallTerraform(c, "metal", "myrack", "3.26.3", map[string]string{})
	})

	require.NoError(t, err)
	assert.Equal(t, [][]string{initArgs, applyArgs}, calls)
	assert.Equal(t, "terraform init\nterraform apply\n", stderr)
	assert.Equal(t, 0, ex.count("output", "-json"))
	assert.Equal(t, int32(0), atomic.LoadInt32(&hits))
}

func TestUpdateParamsRouterMigration(t *testing.T) {
	building := &structs.SystemRouter{Type: "envoy-gateway", Migration: "complete", Gateways: routerGateways("public", "envoy-gateway", "internal", "nginx")}

	root := t.TempDir()
	f := &reconcileFixture{
		rackName:   "myrack",
		moduleVars: []string{"name", "release", "router_type", "router_migration"},
		vars:       map[string]string{"name": "myrack", "release": "3.26.3", "router_type": "envoy-gateway"},
	}
	f.setup(t, root)

	var hits int32
	srv := routerRackServer(t, building, &hits)

	tf := &recordedTerraform{}
	stderr, err := runWithTerraform(t, root, tf, func(c *stdcli.Context) error {
		return Terraform{ctx: c, name: "myrack", provider: "metal", endpoint: srv.URL}.UpdateParams(map[string]string{"router_migration": "complete"})
	})

	require.NoError(t, err)
	assert.Equal(t, [][]string{initArgs, applyArgs}, tf.calls)
	assert.Equal(t, "terraform init\nterraform apply\n"+migrationNoticeServing, stderr)
	assert.Equal(t, "auto", f.readVars(t)["router_migration"])
	assert.Equal(t, int32(1), atomic.LoadInt32(&hits))
}

func TestReconcileBeforeApplyStripsRouterMigration(t *testing.T) {
	root := t.TempDir()
	f := &reconcileFixture{
		rackName:   "myrack",
		moduleVars: []string{"name", "release", "router_type"},
		vars:       map[string]string{"name": "myrack", "release": "3.26.3", "router_type": "envoy-gateway", "router_migration": "complete"},
	}
	f.setup(t, root)

	var hits int32
	srv := routerRackServer(t, nil, &hits)

	var notice string
	stderr := withTerraform(t, root, f.rackName, func(t *testing.T, tf Terraform) {
		tf.endpoint = srv.URL

		var err error
		notice, err = tf.reconcileBeforeApply("3.26.2", f.vars)
		require.NoError(t, err)
	})

	assert.Equal(t, "", notice)
	assert.NotContains(t, f.readVars(t), "router_migration")
	assert.Equal(t, int32(0), atomic.LoadInt32(&hits))
	assert.Contains(t, stderr, "NOTICE: removing parameters not supported by version 3.26.2: router_migration")
}
