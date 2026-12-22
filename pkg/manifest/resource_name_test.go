package manifest_test

import (
	"testing"

	"github.com/convox/convox/pkg/manifest"
	"github.com/stretchr/testify/require"
)

func TestResourceObjectName(t *testing.T) {
	for name, want := range map[string]string{
		"database":   "database",
		"pg16":       "pg",
		"pg16-main":  "pg-main",
		"pg-16":      "pg-",
		"a1.b2":      "a.b",
		"main-db-v2": "main-db-v",
	} {
		require.Equal(t, want, manifest.ResourceObjectName(name), name)
	}
}

func TestResourcesNameConflicts(t *testing.T) {
	tests := []struct {
		name  string
		names []string
		want  [][2]string
	}{
		{"BothWithDigits", []string{"pg14", "pg16"}, [][2]string{{"pg14", "pg16"}}},
		{"OneWithDigits", []string{"pg", "pg16"}, [][2]string{{"pg", "pg16"}}},
		{"Three", []string{"db1", "cache", "db2", "db3"}, [][2]string{{"db1", "db2"}, {"db1", "db3"}}},
		{"DifferentLetters", []string{"pg14", "redis1"}, [][2]string{}},
		{"Single", []string{"pg14"}, [][2]string{}},
		{"RepeatedKey", []string{"database", "database"}, [][2]string{}},
		{"None", nil, [][2]string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rs := manifest.Resources{}
			for _, n := range tt.names {
				rs = append(rs, manifest.Resource{Name: n})
			}
			require.Equal(t, tt.want, rs.NameConflicts())
		})
	}
}

func TestValidateResourceNames(t *testing.T) {
	validate := func(names ...string) error {
		data := "resources:\n"
		for _, n := range names {
			data += "  " + n + ":\n    type: postgres\n"
		}
		m, err := manifest.Load([]byte(data), map[string]string{})
		require.NoError(t, err)
		return m.Validate()
	}

	require.NoError(t, validate("pg14", "pg16"))
	require.NoError(t, validate("pg16-main"))
	require.EqualError(t, validate("pg-16"), "validation errors:\nresource name pg-16 invalid, must not end with a dash after digits are removed")
	require.EqualError(t, validate("pg-"), "validation errors:\nresource name pg- invalid, must not end with a dash after digits are removed")
}
