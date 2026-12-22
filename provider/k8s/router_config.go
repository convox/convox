package k8s

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/convox/convox/pkg/manifest"
	"github.com/pkg/errors"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/client-go/util/exec"
)

const configurationSnippetAnnotation = nginxAnnotationPrefix + "configuration-snippet"

// Exits 4 when nginx loads its running configuration but not a copy with the snippet added.
const routerConfigScript = `d=$(mktemp -d) || exit 3
trap 'rm -rf "$d"' EXIT
cat > "$d/snippet" && cp /etc/nginx/nginx.conf "$d/base" || exit 3
awk -v f="$d/snippet" '
{ print }
/set \$ingress_name +"";/ { found = 1 }
found && !done && /^[ \t]*proxy_next_upstream_tries / { while ((getline line < f) > 0) print line; done = 1 }
END { exit !done }' "$d/base" > "$d/test" || exit 3
nginx -t -c "$d/test" 2>&1 && exit 0
nginx -t -c "$d/base" > /dev/null 2>&1 || exit 3
exit 4
`

var (
	nginxConflict        = regexp.MustCompile(`^"\w+" (?:directive is duplicate$|must be )`)
	nginxErrorLine       = regexp.MustCompile(`(?m)^nginx: \[emerg\] (.+?)(?: in \S+:\d+)?$`)
	nginxModuleDirective = regexp.MustCompile(`^unknown directive "(?:modsecurity|opentelemetry|auth_digest)`)
	nginxSyntaxError     = regexp.MustCompile(`^(?:unknown directive|unexpected|directive|too long parameter|invalid|pcre2?_compile\(\) failed)\b|directive (?:is not allowed here|invalid value)$`)
	nginxUndefinedName   = regexp.MustCompile(`^(?:unknown ".*" variable|zero size shared memory zone ".*")$`)
)

// routerExec runs routerConfigScript in a router pod; overridden in tests.
var routerExec = func(ctx context.Context, p *Provider, pod, text string) (string, error) {
	req := p.Cluster.CoreV1().RESTClient().Post().Resource("pods").Name(pod).Namespace(p.Namespace).SubResource("exec")

	req.VersionedParams(&ac.PodExecOptions{
		Container: "system",
		Command:   []string{"sh", "-c", routerConfigScript},
		Stdin:     true,
		Stdout:    true,
	}, scheme.ParameterCodec)

	e, err := remotecommand.NewSPDYExecutor(p.Config, "POST", req.URL())
	if err != nil {
		return "", err
	}

	var out bytes.Buffer
	done := make(chan error, 1)

	// StreamWithContext ignores the context until the connection is upgraded
	go func() {
		done <- e.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: strings.NewReader(text), Stdout: &out})
	}()

	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case err := <-done:
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return out.String(), err
	}
}

func (p *Provider) validateRouterConfig(app string, m *manifest.Manifest) error {
	if p.RouterType == "contour" {
		return nil
	}

	type check struct{ router, text string }

	checks := map[check][]*manifest.Service{}

	for _, s := range p.routerSnippets(m) {
		if s.key != configurationSnippetAnnotation {
			continue
		}

		ms, err := m.Service(s.service)
		if err != nil {
			return errors.WithStack(err)
		}

		c := check{text: routerSnippetText(s.value, ms.Port.Scheme)}
		if ms.InternalRouter {
			c.router = "-internal"
		}

		checks[c] = append(checks[c], ms)
	}

	annotated := p.nginxAnnotatedServices(m)
	shared := len(checks) > 1 || len(annotated) > 0
	messages := []string{}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	for c, services := range checks {
		reason, err := p.routerConfigError(ctx, c.router, c.text)
		if err != nil {
			fmt.Printf("ns=release at=router_config app=%s service=%s result=unchecked err=%q\n", app, services[0].Name, err)
			continue
		}

		for _, s := range services {
			if reason != "" && snippetAtFault(reason, s.Port.Scheme, annotated[s.Name], shared) {
				messages = append(messages, fmt.Sprintf("service %s: ingress annotation %s is not valid for this rack's router: %s", s.Name, configurationSnippetAnnotation, reason))
			}
		}
	}

	return snippetError(messages)
}

func (p *Provider) routerConfigError(ctx context.Context, router, text string) (string, error) {
	cm, err := p.Cluster.CoreV1().ConfigMaps(p.Namespace).Get(ctx, fmt.Sprintf("nginx%s-configuration", router), am.GetOptions{})
	if err != nil {
		return "", err
	}

	if cm.Data["allow-snippet-annotations"] != "true" || cm.Data["annotations-risk-level"] != "Critical" {
		return "", errors.New("snippets are turned off in the router")
	}

	pods, err := p.Cluster.CoreV1().Pods(p.Namespace).List(ctx, am.ListOptions{LabelSelector: "system=convox,service=ingress-nginx" + router})
	if err != nil {
		return "", err
	}

	for i := range pods.Items {
		pod := &pods.Items[i]
		if pod.DeletionTimestamp != nil || !podReady(pod) {
			continue
		}

		out, err := routerExec(ctx, p, pod.Name, text)

		if ee, ok := err.(exec.ExitError); ok && ee.ExitStatus() == 4 {
			if line := nginxErrorLine.FindStringSubmatch(out); line != nil {
				return line[1], nil
			}
		}

		return "", err
	}

	return "", errors.New("no ready router pod")
}

func (p *Provider) nginxAnnotatedServices(m *manifest.Manifest) map[string]bool {
	reserved := p.reservedNginxAnnotations()
	annotated := map[string]bool{}

	for i := range m.Services {
		for k := range m.Services[i].IngressAnnotationsMap() {
			key := strings.TrimSpace(k)
			if strings.HasPrefix(key, nginxAnnotationPrefix) && key != configurationSnippetAnnotation && !reserved[k] {
				annotated[m.Services[i].Name] = true
			}
		}
	}

	return annotated
}

func routerSnippetText(value, scheme string) string {
	lines := strings.Split(html.UnescapeString(value), "\n")

	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}

	// the router adds these to gRPC locations only
	if scheme == "GRPC" || scheme == "GRPCS" {
		lines = append([]string{"grpc_connect_timeout 60s;", "grpc_send_timeout 60s;", "grpc_read_timeout 60s;"}, lines...)
	}

	return strings.Join(lines, "\n")
}

// snippetAtFault reports whether nginx would also reject the snippet in the service's own location.
// Errors not listed count as no, the tested configuration still holds the release being replaced.
func snippetAtFault(reason, scheme string, annotated, shared bool) bool {
	switch {
	case nginxModuleDirective.MatchString(reason), reason == `unknown "subdomain" variable`:
		return false
	case nginxSyntaxError.MatchString(reason):
		return true
	case nginxUndefinedName.MatchString(reason):
		return !shared
	case reason == `"proxy_pass" directive is duplicate`:
		switch strings.ToLower(scheme) {
		case "grpc", "grpcs", "fcgi":
			return false
		}
	}

	return !annotated && nginxConflict.MatchString(reason)
}
