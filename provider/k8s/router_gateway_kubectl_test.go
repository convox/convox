package k8s

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
)

var kubectlTestClientFlags = []string{
	"--as",
	"--as-group",
	"--as-uid",
	"--as-user-extra",
	"--certificate-authority",
	"--client-certificate",
	"--client-key",
	"--cluster",
	"--context",
	"--disable-compression",
	"--insecure-skip-tls-verify",
	"--kubeconfig",
	"--namespace",
	"--password",
	"--proxy-url",
	"--request-timeout",
	"--server",
	"--tls-server-name",
	"--token",
	"--user",
	"--username",
	"-n",
	"-s",
}

func kubectlTestBinary(t *testing.T, script string) func() []string {
	t.Helper()

	dir := t.TempDir()
	data := "#!/bin/sh\necho \"$@\" >> " + dir + "/args\n" + script
	require.NoError(t, os.WriteFile(filepath.Join(dir, "kubectl"), []byte(data), 0700)) //nolint:gosec // the script has to be executable

	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	return func() []string {
		out, err := os.ReadFile(filepath.Join(dir, "args"))
		if os.IsNotExist(err) || !assert.NoError(t, err) {
			return nil
		}

		return strings.Split(strings.TrimSpace(string(out)), "\n")
	}
}

func TestRouterGatewayKubectlClientFlags(t *testing.T) {
	calls := kubectlTestBinary(t, "cat > /dev/null\n")

	run := newRouterGatewayState(time.Now())

	h := newInstallHarness(t, nil)
	h.st.kubectlApply = func(ctx context.Context, data []byte, args ...string) error {
		if err := run.kubectlApply(ctx, data, args...); err != nil {
			return err
		}
		return h.apply(ctx, data, args...)
	}

	for _, replicas := range []int{2, 1} {
		params := installTestParams
		params.ReplicasMin = replicas
		require.NoError(t, h.p.routerGatewayInstall(context.Background(), h.st, params, installTestRack))
	}

	u := newUninstallHarness(t, uninstallTestTyped(false))
	u.st.kubectlDelete = run.kubectlDelete

	done, err := u.step(uninstallTestStatus(time.Hour), false)
	require.NoError(t, err)
	require.True(t, done)

	got := calls()
	require.Len(t, got, 5)

	for _, call := range got {
		for _, arg := range strings.Fields(call) {
			name, _, _ := strings.Cut(arg, "=")
			require.NotContains(t, kubectlTestClientFlags, name, call)
		}
	}

	require.Equal(t, []string{
		"apply -f - --server-side --field-manager=convox-router-gateway",
		"apply -f - --server-side --field-manager=convox-router-gateway --force-conflicts",
		"apply -f - --server-side --field-manager=convox-router-gateway --force-conflicts",
		"apply -f - --server-side --field-manager=convox-router-gateway --force-conflicts",
		"delete -f - --ignore-not-found --wait=false",
	}, got)
}

func kubectlTestLimits(t *testing.T, timeout, wait time.Duration) {
	t.Helper()

	oldTimeout, oldWait := routerGatewayKubectlTimeout, routerGatewayKubectlWaitDelay
	t.Cleanup(func() { routerGatewayKubectlTimeout, routerGatewayKubectlWaitDelay = oldTimeout, oldWait })

	routerGatewayKubectlTimeout, routerGatewayKubectlWaitDelay = timeout, wait
}

func kubectlTestCancelOnCall(t *testing.T, calls func() []string, n int) context.Context {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	go func() {
		for ctx.Err() == nil {
			if len(calls()) >= n {
				cancel()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	return ctx
}

func TestRouterGatewayKubectlEndedByContext(t *testing.T) {
	require.Equal(t, 2*time.Minute, routerGatewayKubectlTimeout)

	st := newRouterGatewayState(time.Now())

	verbs := map[string]func(context.Context, []byte, ...string) error{
		"apply":  st.kubectlApply,
		"delete": st.kubectlDelete,
	}

	for verb, kubectl := range verbs {
		t.Run(verb+" timeout", func(t *testing.T) {
			kubectlTestBinary(t, "exec sleep 5\n")
			kubectlTestLimits(t, 200*time.Millisecond, 5*time.Second)

			start := time.Now()
			require.EqualError(t, kubectl(context.Background(), nil), "kubectl "+verb+" timed out after 200ms")
			require.Less(t, time.Since(start), 4*time.Second)
		})

		t.Run(verb+" timeout with the output held open", func(t *testing.T) {
			kubectlTestBinary(t, "sleep 5\nexit 0\n")
			kubectlTestLimits(t, 200*time.Millisecond, 200*time.Millisecond)

			start := time.Now()
			require.EqualError(t, kubectl(context.Background(), nil), "kubectl "+verb+" timed out after 200ms")
			require.Less(t, time.Since(start), 4*time.Second)
		})

		t.Run(verb+" canceled", func(t *testing.T) {
			ctx := kubectlTestCancelOnCall(t, kubectlTestBinary(t, "exec sleep 5\n"), 1)

			start := time.Now()
			require.ErrorIs(t, kubectl(ctx, nil), context.Canceled)
			require.Less(t, time.Since(start), 4*time.Second)
		})
	}
}

func TestRouterGatewayKubectlOutput(t *testing.T) {
	st := newRouterGatewayState(time.Now())

	verbs := map[string]func(context.Context, []byte, ...string) error{
		"apply":  st.kubectlApply,
		"delete": st.kubectlDelete,
	}

	for verb, kubectl := range verbs {
		t.Run(verb, func(t *testing.T) {
			kubectlTestBinary(t, "echo first\ncat >&2\nexit 1\n")
			require.EqualError(t, kubectl(context.Background(), []byte("error: second\n")), "first\nerror: second")

			kubectlTestBinary(t, "exit 1\n")
			require.EqualError(t, kubectl(context.Background(), nil), "exit status 1")

			kubectlTestBinary(t, "echo done\n")
			require.NoError(t, kubectl(context.Background(), nil))
		})
	}
}

func TestRouterGatewayPassKubectlEnded(t *testing.T) {
	kubectl := newRouterGatewayState(passTestNow)

	install := func(t *testing.T) *passTestHarness {
		t.Helper()
		h := newPassTestHarness(t, rsParamsConfigMap("type", "envoy-gateway", "migration", "auto"), rsServicePtr("router", routerTypeNginx), passTestNginx(routerGatewayPublic, 2))
		h.st.kubectlApply = kubectl.kubectlApply
		return h
	}

	uninstall := func(t *testing.T) *passTestHarness {
		t.Helper()
		h := newPassTestHarness(t, rsParamsConfigMap("type", "nginx"), rsServicePtr("router", routerTypeNginx), passTestNginx(routerGatewayPublic, 2), passTestStatus(time.Hour), passTestDeployment(routerGatewayDeployment, nil, 1, 1))
		h.st.kubectlDelete = kubectl.kubectlDelete
		return h
	}

	message := func(t *testing.T, h *passTestHarness) string {
		t.Helper()
		require.NoError(t, h.pass())
		st, ok := h.status()
		require.True(t, ok)
		return st.Message
	}

	t.Run("install timeout", func(t *testing.T) {
		kubectlTestBinary(t, "exec sleep 5\n")
		kubectlTestLimits(t, 200*time.Millisecond, 5*time.Second)
		require.Equal(t, "envoy-gateway install: kubectl apply timed out after 200ms", message(t, install(t)))
	})

	t.Run("uninstall timeout", func(t *testing.T) {
		kubectlTestBinary(t, "exec sleep 5\n")
		kubectlTestLimits(t, 200*time.Millisecond, 5*time.Second)
		require.Equal(t, "envoy-gateway uninstall: kubectl delete timed out after 200ms", message(t, uninstall(t)))
	})

	t.Run("uninstall error", func(t *testing.T) {
		kubectlTestBinary(t, `echo 'serviceaccount "envoy-gateway" deleted from rack-system namespace'
echo 'clusterrole.rbac.authorization.k8s.io "convox-gateway-helm" deleted'
echo 'Error from server (Forbidden): deployments.apps "envoy-gateway" is forbidden' >&2
exit 1
`)
		require.Equal(t, `envoy-gateway uninstall: Error from server (Forbidden): deployments.apps "envoy-gateway" is forbidden`, message(t, uninstall(t)))
	})

	t.Run("install canceled", func(t *testing.T) {
		h := install(t)
		ctx := kubectlTestCancelOnCall(t, kubectlTestBinary(t, "exec sleep 5\n"), 1)

		start := time.Now()
		require.ErrorIs(t, h.p.routerGatewayPass(ctx, h.st), context.Canceled)
		require.Less(t, time.Since(start), 4*time.Second)

		_, ok := h.status()
		require.False(t, ok)
	})

	t.Run("manifest canceled", func(t *testing.T) {
		h := install(t)
		for _, crd := range uninstallTestCRDs() {
			require.NoError(t, h.dc.Tracker().Create(routerGatewayCRDGVRs[crd.GetKind()], crd, ""))
		}

		calls := kubectlTestBinary(t, `[ "$(wc -l < "$(dirname "$0")/args")" -eq 1 ] || exec sleep 5`+"\n")
		ctx := kubectlTestCancelOnCall(t, calls, 2)

		start := time.Now()
		require.ErrorIs(t, h.p.routerGatewayPass(ctx, h.st), context.Canceled)
		require.Less(t, time.Since(start), 4*time.Second)
		require.Len(t, calls(), 2)

		_, ok := h.status()
		require.False(t, ok)
	})

	t.Run("uninstall canceled", func(t *testing.T) {
		h := uninstall(t)
		before, _ := h.status()
		ctx := kubectlTestCancelOnCall(t, kubectlTestBinary(t, "exec sleep 5\n"), 1)

		start := time.Now()
		require.ErrorIs(t, h.p.routerGatewayPass(ctx, h.st), context.Canceled)
		require.Less(t, time.Since(start), 4*time.Second)

		after, ok := h.status()
		require.True(t, ok)
		require.Equal(t, before, after)

		_, err := h.kk.Tracker().Get(appsv1.SchemeGroupVersion.WithResource("deployments"), "rack-system", routerGatewayDeployment)
		require.NoError(t, err)
	})
}
