package k8s

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	tmock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	utilexec "k8s.io/client-go/util/exec"
)

const (
	snippetKey     = "nginx.ingress.kubernetes.io/configuration-snippet"
	invalidSnippet = "is not valid for this rack's router: "
)

type routerRun struct {
	pod, text string
}

func stubRouterExec(t *testing.T, out string, err error) *[]routerRun {
	t.Helper()
	runs := &[]routerRun{}
	original := routerExec
	t.Cleanup(func() { routerExec = original })
	routerExec = func(ctx context.Context, _ *Provider, pod, text string) (string, error) {
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), 15*time.Second)
		*runs = append(*runs, routerRun{pod, text})
		return out, err
	}
	return runs
}

func rejectedBy(message string) (string, error) {
	out := fmt.Sprintf("2026/12/22 19:25:15 [emerg] 7#7: %[1]s\nnginx: [emerg] %[1]s\nnginx: configuration file /tmp/tmp.dEiLHn/test test failed\n", message)
	return out, utilexec.CodeExitError{Err: errors.New("command terminated with exit code 4"), Code: 4}
}

func createRouter(t *testing.T, kk *fake.Clientset, suffix string, config map[string]string) {
	t.Helper()

	_, err := kk.CoreV1().ConfigMaps("ns1").Create(context.TODO(), &ac.ConfigMap{
		ObjectMeta: am.ObjectMeta{Name: "nginx" + suffix + "-configuration"},
		Data:       config,
	}, am.CreateOptions{})
	require.NoError(t, err)

	deleted := am.Now()

	for _, pod := range []struct {
		name    string
		ready   ac.ConditionStatus
		deleted *am.Time
	}{
		{"a-starting", ac.ConditionFalse, nil},
		{"b-draining", ac.ConditionTrue, &deleted},
		{"c-ready", ac.ConditionTrue, nil},
	} {
		_, err := kk.CoreV1().Pods("ns1").Create(context.TODO(), &ac.Pod{
			ObjectMeta: am.ObjectMeta{
				Name:              "ingress-nginx" + suffix + "-" + pod.name,
				Labels:            map[string]string{"system": "convox", "service": "ingress-nginx" + suffix},
				DeletionTimestamp: pod.deleted,
				Finalizers:        []string{"test"},
			},
			Status: ac.PodStatus{Conditions: []ac.PodCondition{{Type: ac.PodReady, Status: pod.ready}}},
		}, am.CreateOptions{})
		require.NoError(t, err)
	}
}

func snippetsAllowed() map[string]string {
	return map[string]string{"allow-snippet-annotations": "true", "annotations-risk-level": "Critical"}
}

func routerConfigProvider(t *testing.T) *Provider {
	t.Helper()
	p, kk := snippetProvider(t)
	createRouter(t, kk, "", snippetsAllowed())
	createRouter(t, kk, "-internal", snippetsAllowed())
	return p
}

func TestValidateRouterConfig_Errors(t *testing.T) {
	const always, release, own, never = "always", "release", "own", "never"

	tests := []struct {
		message string
		scheme  string
		refused string
	}{
		{`unknown directive "more_set_headerz" in /tmp/tmp.dEiLHn/test:302`, "http", always},
		{`unexpected "w" in /tmp/tmp.dEiLHn/test:338`, "http", always},
		{`unexpected end of file, expecting "}" in /tmp/tmp.dEiLHn/test:640`, "http", always},
		{`directive "deny" is not terminated by ";" in /tmp/tmp.dEiLHn/test:303`, "http", always},
		{`directive "if" has no opening "{" in /tmp/tmp.dEiLHn/test:303`, "http", always},
		{`too long parameter, probably missing terminating """ character in /tmp/tmp.dEiLHn/test:302`, "http", always},
		{`invalid number of arguments in "proxy_set_header" directive in /tmp/tmp.dEiLHn/test:302`, "http", always},
		{`invalid value "yes" in "gzip" directive, it must be "on" or "off" in /tmp/tmp.dEiLHn/test:302`, "http", always},
		{`"worker_processes" directive is not allowed here in /tmp/tmp.dEiLHn/test:302`, "http", always},
		{`"proxy_read_timeout" directive invalid value in /tmp/tmp.dEiLHn/test:302`, "http", always},
		{`invalid condition "$http_x" in /tmp/tmp.dEiLHn/test:302`, "http", always},
		{`invalid URL prefix in /tmp/tmp.dEiLHn/test:302`, "http", always},
		{`pcre_compile() failed: missing ) in "^/(a" in /tmp/tmp.dEiLHn/test:302`, "http", always},
		{`unknown "nosuchvar" variable`, "http", release},
		{`zero size shared memory zone "nope"`, "http", release},
		{`"proxy_read_timeout" directive is duplicate in /tmp/tmp.dEiLHn/test:302`, "http", own},
		{`"proxy_pass" directive is duplicate in /tmp/tmp.dEiLHn/test:306`, "https", own},
		{`"proxy_busy_buffers_size" must be less than the size of all "proxy_buffers" minus one buffer in /tmp/tmp.dEiLHn/test:623`, "http", own},
		{`"grpc_read_timeout" directive is duplicate in /tmp/tmp.dEiLHn/test:305`, "GRPC", own},
		{`"proxy_pass" directive is duplicate in /tmp/tmp.dEiLHn/test:306`, "GRPC", never},
		{`"proxy_pass" directive is duplicate in /tmp/tmp.dEiLHn/test:306`, "grpcs", never},
		{`"proxy_pass" directive is duplicate in /tmp/tmp.dEiLHn/test:306`, "fcgi", never},
		{`access_log "/tmp/a.log" already defined with conflicting parameters in /tmp/tmp.dEiLHn/test:302`, "http", never},
		{`the same path name "/tmp/a" in /tmp/tmp.dEiLHn/test:302 has the different levels than in /tmp/tmp.dEiLHn/test:900`, "http", never},
		{`duplicate upstream "a" in /tmp/tmp.dEiLHn/test:302`, "http", never},
		{`limit_req_zone "a" is already bound to key "$binary_remote_addr" in /tmp/tmp.dEiLHn/test:302`, "http", never},
		{`open() "/nope.conf" failed (2: No such file or directory) in /tmp/tmp.dEiLHn/test:302`, "http", never},
		{`host not found in upstream "api.rack1-app1.svc.cluster.local" in /tmp/tmp.dEiLHn/test:303`, "http", never},
		{`duplicate location "/healthz" in /tmp/tmp.dEiLHn/test:315`, "http", never},
		{`unknown "subdomain" variable`, "http", never},
		{`unknown directive "modsecurity_rules" in /tmp/tmp.dEiLHn/test:302`, "http", never},
		{`unknown directive "opentelemetry_attribute" in /tmp/tmp.dEiLHn/test:302`, "http", never},
		{`unknown directive "auth_digest_timeout" in /tmp/tmp.dEiLHn/test:302`, "http", never},
	}

	for _, tt := range tests {
		t.Run(tt.message+" "+tt.scheme, func(t *testing.T) {
			p := routerConfigProvider(t)
			reason, _, _ := strings.Cut(tt.message, " in /tmp/")

			check := func(own, sibling []string) error {
				out, err := rejectedBy(tt.message)
				stubRouterExec(t, out, err)
				web := snippetService("web", append([]string{snippetKey, "x y;"}, own...)...)
				web.Port.Scheme = tt.scheme
				return p.validateRouterConfig("app1", &manifest.Manifest{Services: manifest.Services{web, snippetService("api", sibling...)}})
			}

			other := []string{"nginx.ingress.kubernetes.io/proxy-buffer-size", "128k"}
			unrelated := []string{"nginx.ingress.kubernetes.io/server-snippet", "dropped;", "example.com/team", "a"}

			for _, c := range []struct {
				err     error
				refused bool
			}{
				{check(nil, nil), tt.refused != never},
				{check(unrelated, unrelated), tt.refused != never},
				{check(nil, other), tt.refused == always || tt.refused == own},
				{check(other, nil), tt.refused == always},
			} {
				if c.refused {
					require.EqualError(t, c.err, "service web: ingress annotation "+snippetKey+" "+invalidSnippet+reason)
				} else {
					require.NoError(t, c.err)
				}
			}
		})
	}
}

func TestValidateRouterConfig_VariableFromSibling(t *testing.T) {
	stubRouterExec(t, "", nil)
	routerExec = func(_ context.Context, _ *Provider, _, text string) (string, error) {
		if strings.HasPrefix(text, "set ") {
			return "", nil
		}
		return rejectedBy(`unknown "tenant" variable`)
	}

	p := routerConfigProvider(t)
	web := snippetService("web", snippetKey, "proxy_set_header X-Tenant $tenant;")

	require.NoError(t, p.validateRouterConfig("app1", &manifest.Manifest{Services: manifest.Services{web, snippetService("api", snippetKey, "set $tenant a;")}}))
	require.ErrorContains(t, p.validateRouterConfig("app1", &manifest.Manifest{Services: manifest.Services{web}}), `unknown "tenant" variable`)
}

func TestValidateRouterConfig_Unchecked(t *testing.T) {
	_, code4 := rejectedBy("")

	tests := []struct {
		name string
		out  string
		err  error
	}{
		{"accepted", "nginx: configuration file /tmp/tmp.dEiLHn/test test is successful\n", nil},
		{"exit 3", `nginx: [emerg] unknown directive "x" in /tmp/t:1`, utilexec.CodeExitError{Err: errors.New("exit 3"), Code: 3}},
		{"killed", `nginx: [emerg] unknown directive "x" in /tmp/t:1`, utilexec.CodeExitError{Err: errors.New("exit 137"), Code: 137}},
		{"rejected without an error line", "", code4},
		{"exec failed", "", errors.New("error dialing backend")},
		{"timeout", "", context.DeadlineExceeded},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runs := stubRouterExec(t, tt.out, tt.err)
			p := routerConfigProvider(t)

			require.NoError(t, p.validateRouterConfig("app1", &manifest.Manifest{Services: manifest.Services{snippetService("web", snippetKey, "x y;")}}))
			require.Len(t, *runs, 1)
		})
	}
}

func TestValidateRouterConfig_NoExec(t *testing.T) {
	bad := snippetService("web", snippetKey, "bad;")
	internal := snippetService("web", snippetKey, "bad;")
	internal.Internal = true
	internalRouter := snippetService("web", snippetKey, "bad;")
	internalRouter.InternalRouter = true

	tests := []struct {
		name    string
		router  string
		config  map[string]string
		service manifest.Service
	}{
		{"no annotation", "nginx", snippetsAllowed(), snippetService("web")},
		{"other snippet", "nginx", snippetsAllowed(), snippetService("web", "nginx.ingress.kubernetes.io/auth-snippet", "bad;")},
		{"other prefix", "nginx", snippetsAllowed(), snippetService("web", "example.com/configuration-snippet", "bad;")},
		{"internal service", "nginx", snippetsAllowed(), internal},
		{"contour", "contour", snippetsAllowed(), bad},
		{"no router", "nginx", nil, bad},
		{"snippets off", "nginx", map[string]string{"allow-snippet-annotations": "false", "annotations-risk-level": "Critical"}, bad},
		{"snippets off in the internal router", "nginx", snippetsAllowed(), internalRouter},
		{"risk level lowered", "nginx", map[string]string{"allow-snippet-annotations": "true", "annotations-risk-level": "High"}, bad},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := rejectedBy(`unknown directive "bad"`)
			runs := stubRouterExec(t, out, err)
			p, kk := snippetProvider(t)
			p.RouterType = tt.router
			if tt.config != nil {
				createRouter(t, kk, "", tt.config)
				createRouter(t, kk, "-internal", map[string]string{"allow-snippet-annotations": "false"})
			}

			require.NoError(t, p.validateRouterConfig("app1", &manifest.Manifest{Services: manifest.Services{tt.service}}))
			require.Empty(t, *runs)
		})
	}
}

func TestValidateRouterConfig_Runs(t *testing.T) {
	internal := snippetService("admin", snippetKey, "bad;")
	internal.InternalRouter = true
	grpc := snippetService("rpc", snippetKey, "bad;")
	grpc.Port.Scheme = "GRPC"
	grpcs := snippetService("rpcs", snippetKey, "lower;")
	grpcs.Port.Scheme = "grpcs"
	upper := snippetService("upper", snippetKey, "upper;")
	upper.Port.Scheme = "GRPCS"

	out, err := rejectedBy(`unknown directive "bad" in /tmp/tmp.dEiLHn/test:302`)
	runs := stubRouterExec(t, out, err)
	p := routerConfigProvider(t)

	verr := p.validateRouterConfig("app1", &manifest.Manifest{Services: manifest.Services{
		snippetService("web", snippetKey, "\u00a0bad;\u00a0\r"),
		snippetService("api", snippetKey, "bad;"),
		snippetService("quoted", snippetKey, "bad &#34;x&#34;;\n  worse;"),
		internal,
		grpc,
		grpcs,
		upper,
	}})

	want := []string{}
	for _, service := range []string{"admin", "api", "quoted", "rpc", "rpcs", "upper", "web"} {
		want = append(want, "service "+service+": ingress annotation "+snippetKey+" "+invalidSnippet+`unknown directive "bad"`)
	}
	require.EqualError(t, verr, strings.Join(want, "\n"))

	require.ElementsMatch(t, []routerRun{
		{"ingress-nginx-c-ready", "bad;"},
		{"ingress-nginx-c-ready", "bad \"x\";\nworse;"},
		{"ingress-nginx-internal-c-ready", "bad;"},
		{"ingress-nginx-c-ready", "grpc_connect_timeout 60s;\ngrpc_send_timeout 60s;\ngrpc_read_timeout 60s;\nbad;"},
		{"ingress-nginx-c-ready", "lower;"},
		{"ingress-nginx-c-ready", "grpc_connect_timeout 60s;\ngrpc_send_timeout 60s;\ngrpc_read_timeout 60s;\nupper;"},
	}, *runs)
}

func TestReleasePromote_RouterConfig(t *testing.T) {
	tests := []struct {
		name    string
		release string
		opts    structs.ReleasePromoteOptions
		disable bool
		refusal string
		runs    int
	}{
		{"new release", "rel2", structs.ReleasePromoteOptions{}, false, invalidSnippet + `unknown directive "bad"`, 1},
		{"force", "rel2", structs.ReleasePromoteOptions{Force: options.Bool(true)}, false, "", 0},
		{"current release", "rel1", structs.ReleasePromoteOptions{}, false, "", 0},
		{"snippets refused by the rack", "rel2", structs.ReleasePromoteOptions{}, true, snippetRefusal, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := rejectedBy(`unknown directive "bad" in /tmp/tmp.dEiLHn/test:302`)
			runs := stubRouterExec(t, out, err)
			p, aa := snippetPromoteProvider(t, tt.disable, "bad;")
			kk, ok := p.Cluster.(*fake.Clientset)
			require.True(t, ok)
			createRouter(t, kk, "", snippetsAllowed())

			err = p.ReleasePromote("app1", tt.release, tt.opts)
			require.Len(t, *runs, tt.runs)
			if tt.refusal == "" {
				require.NoError(t, err)
				aa.AssertCalled(t, "Apply", tmock.Anything, tmock.Anything, tmock.Anything)
				return
			}
			require.ErrorContains(t, err, tt.refusal)
			aa.AssertNotCalled(t, "Apply", tmock.Anything, tmock.Anything, tmock.Anything)
		})
	}
}

func TestRouterExec_Timeout(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()

	request := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		line, _ := bufio.NewReader(c).ReadString('\n')
		request <- line
		<-t.Context().Done()
		_ = c.Close()
	}()

	config := &rest.Config{Host: "http://" + l.Addr().String()}
	cluster, err := kubernetes.NewForConfig(config)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	started := time.Now()
	_, err = routerExec(ctx, &Provider{Cluster: cluster, Config: config, Namespace: "ns1"}, "ingress-nginx-0", "bad;")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(started), 5*time.Second)

	line := <-request
	require.Contains(t, line, "POST /api/v1/namespaces/ns1/pods/ingress-nginx-0/exec?")
	require.Contains(t, line, "container=system")
	require.Contains(t, line, "stdin=true")
	require.Contains(t, line, "stdout=true")
}

func TestRouterConfigScript(t *testing.T) {
	conf, err := os.ReadFile("testdata/router-nginx.conf")
	require.NoError(t, err)

	server := func(name string) string {
		_, rest, ok := strings.Cut(string(conf), "## start server "+name)
		require.True(t, ok)
		block, _, ok := strings.Cut(rest, "## end server "+name)
		require.True(t, ok)
		return block
	}
	block := server("_")
	tries := "\t\t\tproxy_next_upstream_tries               3;\n"
	inserted := func(text string) string {
		return strings.Replace(string(conf), block, strings.Replace(block, tries, tries+text+"\n", 1), 1)
	}

	tests := []struct {
		name   string
		conf   string
		text   string
		code   int
		tested string
	}{
		{"accepted", string(conf), "more_set_headers \"X: \\\\1 $host\";\nadd_header A b;", 0, inserted("more_set_headers \"X: \\\\1 $host\";\nadd_header A b;")},
		{"rejected", string(conf), "BAD;", 4, inserted("BAD;")},
		{"router already broken", string(conf) + "BAD;\n", "add_header A b;", 3, ""},
		{"no default server", server("web.example.org"), "BAD;", 3, ""},
		{"cut short", string(conf[:bytes.Index(conf, []byte(block))+len(block)/3]), "BAD;", 3, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tmp := filepath.Join(dir, "tmp")
			require.NoError(t, os.Mkdir(tmp, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "nginx.conf"), []byte(tt.conf), 0o600))
			stub := "#!/bin/sh\n[ -f " + dir + "/tested ] || cp \"$3\" " + dir + "/tested\nif grep -q BAD \"$3\"; then echo 'nginx: [emerg] unknown directive \"BAD\" in '\"$3\":1 >&2; exit 1; fi\n"
			require.NoError(t, os.WriteFile(filepath.Join(dir, "nginx"), []byte(stub), 0o700)) //nolint:gosec // the stub must be executable

			script := strings.ReplaceAll(routerConfigScript, "/etc/nginx/nginx.conf", filepath.Join(dir, "nginx.conf"))
			cmd := exec.Command("sh", "-c", script)
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "TMPDIR="+tmp)
			cmd.Stdin = strings.NewReader(tt.text)
			out, _ := cmd.Output()

			require.Equal(t, tt.code, cmd.ProcessState.ExitCode())

			if tt.code == 4 {
				require.Equal(t, `unknown directive "BAD"`, nginxErrorLine.FindStringSubmatch(string(out))[1])
			}

			if tt.tested != "" {
				tested, err := os.ReadFile(filepath.Join(dir, "tested"))
				require.NoError(t, err)
				require.Equal(t, tt.tested, string(tested))
			}

			left, err := os.ReadDir(tmp)
			require.NoError(t, err)
			require.Empty(t, left)
		})
	}
}
