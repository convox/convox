package k8s

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func storedJwtSignKey(t *testing.T, cs *fake.Clientset) string {
	t.Helper()

	s, err := cs.CoreV1().Secrets("rack-system").Get(context.TODO(), ConvoxJwtSecretName, am.GetOptions{})
	require.NoError(t, err)

	return base64.StdEncoding.EncodeToString(s.Data["signKey"])
}

func TestSystemJwtSignKeyCreatedOnce(t *testing.T) {
	cs := fake.NewClientset()
	first := &Provider{Name: "rack", Namespace: "rack-system", Cluster: cs}
	second := &Provider{Name: "rack", Namespace: "rack-system", Cluster: cs}

	k1, err := first.SystemJwtSignKey()
	require.NoError(t, err)
	require.NotEmpty(t, k1)

	k2, err := second.SystemJwtSignKey()
	require.NoError(t, err)
	require.Equal(t, k1, k2)
	require.Equal(t, k1, storedJwtSignKey(t, cs))

	s, err := cs.CoreV1().Secrets("rack-system").Get(context.TODO(), ConvoxJwtSecretName, am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"system": "convox", "rack": "rack"}, s.Labels)
}

func TestSystemJwtSignKeyKeepsKeyCreatedByAnotherPod(t *testing.T) {
	cs := fake.NewClientset()
	first := &Provider{Name: "rack", Namespace: "rack-system", Cluster: cs}
	second := &Provider{Name: "rack", Namespace: "rack-system", Cluster: cs}

	missed := false

	cs.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		if !missed {
			missed = true
			return true, nil, kerr.NewNotFound(schema.GroupResource{Resource: "secrets"}, ConvoxJwtSecretName)
		}

		return false, nil, nil
	})

	k1, err := first.SystemJwtSignKey()
	require.NoError(t, err)

	missed = false

	k2, err := second.SystemJwtSignKey()
	require.NoError(t, err)
	require.Equal(t, k1, k2, "a pod that saw no key must use the one created meanwhile")
	require.Equal(t, k1, storedJwtSignKey(t, cs))
}

func TestSystemJwtSignKeyFillsSecretWithoutKey(t *testing.T) {
	cs := fake.NewClientset()
	p := &Provider{Name: "rack", Namespace: "rack-system", Cluster: cs}

	_, err := cs.CoreV1().Secrets("rack-system").Create(context.TODO(), &ac.Secret{ObjectMeta: am.ObjectMeta{Name: ConvoxJwtSecretName}}, am.CreateOptions{})
	require.NoError(t, err)

	key, err := p.SystemJwtSignKey()
	require.NoError(t, err)
	require.NotEmpty(t, key)
	require.Equal(t, key, storedJwtSignKey(t, cs))
}

func TestSystemJwtSignKeyRotateAfterCreate(t *testing.T) {
	cs := fake.NewClientset()
	p := &Provider{Name: "rack", Namespace: "rack-system", Cluster: cs}

	created, err := p.SystemJwtSignKey()
	require.NoError(t, err)

	_, err = p.updateJwtSignKey()
	require.NoError(t, err)

	rotated, err := p.SystemJwtSignKey()
	require.NoError(t, err)
	require.NotEqual(t, created, rotated)
	require.Equal(t, rotated, storedJwtSignKey(t, cs))
}
