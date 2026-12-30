package aws_test

import (
	"context"
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/aws"
	"github.com/stretchr/testify/require"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestInitializeRackCA(t *testing.T) {
	tests := []struct {
		name        string
		router      string
		issuer      string
		internalTLS bool
		want        bool
	}{
		{"nginx letsencrypt", "nginx", "letsencrypt", true, false},
		{"nginx unset", "nginx", "", true, false},
		{"nginx self-signed", "nginx", "self-signed", true, true},
		{"contour internal tls", "contour", "letsencrypt", true, true},
		{"contour without internal tls", "contour", "letsencrypt", false, false},
		{"contour self-signed without internal tls", "contour", "self-signed", false, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testProvider(t, func(p *aws.Provider) {
				p.RouterType = tt.router
				p.APICertIssuer = tt.issuer
				p.ContourInternalTLS = tt.internalTLS

				require.NoError(t, p.Initialize(structs.ProviderOptions{}))

				_, err := p.Cluster.CoreV1().Secrets(p.Namespace).Get(context.TODO(), "ca", am.GetOptions{})
				if tt.want {
					require.NoError(t, err)
					return
				}
				require.True(t, kerr.IsNotFound(err), "%v", err)
			})
		})
	}
}
