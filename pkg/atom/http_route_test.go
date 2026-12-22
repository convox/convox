package atom

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

const testHttpRouteDocument = `apiVersion: http.keda.sh/v1beta1
kind: InterceptorRoute
metadata:
  name: web
`

func TestApplyTemplateHttpRoute(t *testing.T) {
	for name, tc := range map[string]struct {
		served []*am.APIResourceList
		want   bool
	}{
		"add-on installed": {[]*am.APIResourceList{{GroupVersion: "http.keda.sh/v1beta1"}}, true},
		"add-on removed":   {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			calls := stubKubectl(t, nil, nil)

			k8s := fake.NewSimpleClientset()
			k8s.Resources = tc.served

			_, err := (&Client{k8s: k8s}).applyTemplate("ns1", testStream(testHttpRouteDocument, testDeploymentDocument), "atom=abc")
			require.NoError(t, err)

			require.Len(t, *calls, 1)
			applied := string((*calls)[0].data)
			assert.Equal(t, tc.want, httpRouteDocument.MatchString(applied))
			assert.Contains(t, applied, "kind: Deployment")
		})
	}
}
