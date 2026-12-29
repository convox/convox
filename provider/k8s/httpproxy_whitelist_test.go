package k8s

import (
	"strings"
	"testing"

	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/mock"
	"github.com/convox/convox/pkg/templater"
	"github.com/convox/convox/provider/k8s/template"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/yaml"
)

func TestRenderTemplateHTTPProxyWhitelistOnRoutes(t *testing.T) {
	type policy struct {
		Cidr   string `json:"cidr"`
		Source string `json:"source"`
	}

	type httpProxy struct {
		Spec struct {
			VirtualHost map[string]interface{} `json:"virtualhost"`
			Routes      []struct {
				IPAllowPolicy []policy `json:"ipAllowPolicy"`
			} `json:"routes"`
		} `json:"spec"`
	}

	p := Provider{Engine: &mock.TestEngine{}}
	p.templater = templater.New(template.TemplatesFS)

	tests := []struct {
		name          string
		proxyProtocol bool
		redirect      bool
		whitelist     []string
		want          []policy
	}{
		{name: "none", redirect: true},
		{name: "peer", redirect: true, whitelist: []string{"10.0.0.0/8", "192.168.0.1"}, want: []policy{{"10.0.0.0/8", "Peer"}, {"192.168.0.1", "Peer"}}},
		{name: "remote", proxyProtocol: true, whitelist: []string{"10.0.0.0/8"}, want: []policy{{"10.0.0.0/8", "Remote"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params := httpProxyRenderParams("contour", tt.proxyProtocol, tt.whitelist, "infinity")
			params["Service"] = manifest.Service{
				Name:    "web",
				Domains: manifest.ServiceDomains{"a.example.com", "b.example.com"},
				Port:    manifest.ServicePortScheme{Port: 8080, Scheme: "http"},
				Tls:     manifest.ServiceTls{Redirect: tt.redirect},
			}

			data, err := p.RenderTemplate("app/httpproxy", params)
			require.NoError(t, err)

			docs := strings.Split(string(data), "---\n")
			require.Len(t, docs, 3)

			for _, doc := range docs {
				var hp httpProxy
				require.NoError(t, yaml.Unmarshal([]byte(doc), &hp))
				require.NotContains(t, hp.Spec.VirtualHost, "ipAllowPolicy", "also filters the HTTP-01 solver route")
				require.NotEmpty(t, hp.Spec.Routes)
				for _, r := range hp.Spec.Routes {
					require.Equal(t, tt.want, r.IPAllowPolicy)
				}
			}
		})
	}
}
