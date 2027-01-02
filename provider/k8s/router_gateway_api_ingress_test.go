package k8s

import (
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
	networkingv1 "k8s.io/api/networking/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestRouterGatewayAcceptsApiIngressAnnotations(t *testing.T) {
	data, err := os.ReadFile("../../terraform/api/k8s/main.tf")
	require.NoError(t, err)

	blocks := regexp.MustCompile(`(?s)resource "kubernetes_ingress_v1" "\w+" \{.*?\n\}`).FindAllString(string(data), -1)
	require.Len(t, blocks, 2)

	for _, block := range blocks {
		name := regexp.MustCompile(`name\s*=\s*"([\w-]+-ing-v1)"`).FindStringSubmatch(block)
		require.Len(t, name, 2)

		annotations := map[string]string{}
		for _, m := range regexp.MustCompile(`"(nginx\.ingress\.kubernetes\.io/[\w-]+)"\s*[:=]\s*"([^"]*)"`).FindAllStringSubmatch(block, -1) {
			annotations[m[1]] = m[2]
		}
		require.NotEmpty(t, annotations, name[1])

		_, blocked := parseIngressSettings(&networkingv1.Ingress{ObjectMeta: am.ObjectMeta{Name: name[1], Namespace: "rack-system", Annotations: annotations}})
		require.Empty(t, blocked, name[1])
	}
}

func TestRouterGatewayBlocksApiAnnotationsOnApps(t *testing.T) {
	for name, value := range map[string]string{"proxy-next-upstream-timeout": "12", "proxy-request-buffering": "off"} {
		_, blocked := parseIngressSettings(&networkingv1.Ingress{ObjectMeta: am.ObjectMeta{
			Name:        "web",
			Namespace:   "rack-myapp",
			Annotations: map[string]string{nginxAnnotationPrefix + name: value},
		}})
		require.Equal(t, []string{"annotation nginx.ingress.kubernetes.io/" + name + " is not supported"}, blocked)
	}
}
