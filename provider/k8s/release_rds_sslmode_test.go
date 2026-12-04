package k8s

import (
	"testing"

	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/aws/provisioner"
	"github.com/stretchr/testify/require"
)

func TestReleaseTemplateCustomResourceRdsPostgresSSLMode(t *testing.T) {
	tests := []struct {
		requireTLS bool
		want       string
	}{
		{true, "URL: postgres://app:pw@db.rds.amazonaws.com:5432/app?sslmode=require\n"},
		{false, "URL: postgres://app:pw@db.rds.amazonaws.com:5432/app?sslmode=disable\n"},
	}

	for _, tt := range tests {
		p, _ := resourceRenderProvider("")
		conn := &provisioner.ConnectionInfo{Host: "db.rds.amazonaws.com", Port: "5432", UserName: "app", Password: "pw", Database: "app", RequireTLS: tt.requireTLS}

		data, err := p.releaseTemplateCustomResource("", &structs.App{Name: "app1"}, nil, manifest.Resource{Type: "rds-postgres", Name: "db"}, conn)
		require.NoError(t, err)
		require.Contains(t, string(data), tt.want)
	}
}
