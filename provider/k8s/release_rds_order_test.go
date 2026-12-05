package k8s

import (
	"testing"

	"github.com/convox/convox/pkg/manifest"
	"github.com/stretchr/testify/require"
)

func resourceNames(rs manifest.Resources) []string {
	names := []string{}
	for _, r := range rs {
		names = append(names, r.Name)
	}
	return names
}

func TestRdsProvisionOrder(t *testing.T) {
	p := newTestAwsProvider()

	tests := []struct {
		name string
		in   manifest.Resources
		want []string
	}{
		{
			name: "replica above its source",
			in: manifest.Resources{
				{Name: "dbrr", Type: "rds-postgres", Options: map[string]string{"readSourceDB": "#convox.resources.mydb"}},
				{Name: "mydb", Type: "rds-postgres", Options: map[string]string{"class": "db.t3.large"}},
			},
			want: []string{"mydb", "dbrr"},
		},
		{
			name: "documented order with other resources",
			in: manifest.Resources{
				{Name: "mydb", Type: "rds-postgres"},
				{Name: "dbrr", Type: "rds-postgres", Options: map[string]string{"readSourceDB": "#convox.resources.mydb"}},
				{Name: "cache", Type: "redis", Options: map[string]string{"readSourceDB": "#convox.resources.mydb"}},
				{Name: "other", Type: "rds-mysql"},
			},
			want: []string{"mydb", "cache", "other", "dbrr"},
		},
		{
			name: "source identifier key in any case",
			in: manifest.Resources{
				{Name: "ext", Type: "rds-postgres", Options: map[string]string{"sourcedbinstanceidentifier": "external-db"}},
				{Name: "mydb", Type: "rds-postgres"},
			},
			want: []string{"mydb", "ext"},
		},
		{
			name: "empty readSourceDB",
			in: manifest.Resources{
				{Name: "a", Type: "rds-postgres", Options: map[string]string{"readSourceDB": ""}},
				{Name: "b", Type: "rds-postgres"},
			},
			want: []string{"a", "b"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := resourceNames(tt.in)

			require.Equal(t, tt.want, resourceNames(p.rdsProvisionOrder("app1", tt.in)))
			require.Equal(t, before, resourceNames(tt.in))
		})
	}
}
