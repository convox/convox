package atom

import (
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes/fake"
)

func TestApplyTemplateKeepsEmptyOwnerReferences(t *testing.T) {
	calls := stubKubectl(t, nil, nil)

	data := []byte(`apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  labels:
    app: app1
  name: cert-web
  ownerReferences: []
spec:
  secretName: cert-web
`)

	c := &Client{k8s: fake.NewSimpleClientset()}

	_, err := c.applyTemplate("ns1", data, "atom=abc")
	require.NoError(t, err)

	require.Len(t, *calls, 1)
	require.Contains(t, string((*calls)[0].data), "\n  ownerReferences: []\n")
}
