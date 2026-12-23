package manifest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	yaml "gopkg.in/yaml.v2"
)

var containerizedTypes = []string{"postgres", "mysql", "mariadb", "redis", "memcached", "postgis"}

func loadResources(t *testing.T, data string) Resources {
	t.Helper()

	m, err := Load([]byte(data), map[string]string{"V": "8.0"})
	require.NoError(t, err)

	return m.Resources
}

func versionManifest(resource, version string) string {
	return fmt.Sprintf("resources:\n  db:\n    %s\n    options:\n      version: %s\n", resource, version)
}

func yamlFloatText(t *testing.T, scalar string) string {
	t.Helper()

	var ms yaml.MapSlice
	require.NoError(t, yaml.Unmarshal([]byte("v: "+scalar), &ms))

	data, err := yaml.Marshal(ms)
	require.NoError(t, err)

	var out map[string]string
	require.NoError(t, yaml.Unmarshal(data, &out))

	return out["v"]
}

func TestFloatVersion(t *testing.T) {
	long := strings.Repeat("9", 320) + ".5"

	for in, want := range map[string]string{
		"8.0":       "8",
		"10.10":     "10.1",
		"8.00":      "8",
		"0.10":      "0.1",
		"1000000.0": "1e+06",
		"10.6":      "10.6",
		"8":         "8",
		"8.0.40":    "8.0.40",
		"16-trixie": "16-trixie",
		"+8.0":      "+8.0",
		".5":        ".5",
		"5.":        "5.",
		"1e3":       "1e3",
		"":          "",
		long:        long,
	} {
		require.Equal(t, want, floatVersion(in), in)
	}
}

func TestResourceVersionKeepsWrittenDecimal(t *testing.T) {
	for _, typ := range containerizedTypes {
		for _, version := range []string{"8.0", "10.10", "8.00", "0.10", "1000000.0", "${V}"} {
			t.Run(typ+" "+version, func(t *testing.T) {
				written := strings.ReplaceAll(version, "${V}", "8.0")
				float := yamlFloatText(t, written)
				require.NotEqual(t, written, float)

				r := loadResources(t, versionManifest("type: "+typ, version))[0]
				require.Equal(t, written, r.Options["version"])
				require.Equal(t, float, r.VersionAsFloat)
			})
		}
	}
}

func TestResourceVersionLeftAsRead(t *testing.T) {
	long := strings.Repeat("9", 320) + ".5"

	for _, typ := range containerizedTypes {
		for _, version := range []string{`"8.0"`, `'8.0'`, "8", "10.6", "16-trixie", "8.0.40", "~", "0x10", "010", "1e3", "+8.0", ".5", "5.", "1_000", long} {
			t.Run(typ+" "+version, func(t *testing.T) {
				r := loadResources(t, versionManifest("type: "+typ, version))[0]
				require.Equal(t, yamlFloatText(t, version), r.Options["version"])
				require.Empty(t, r.VersionAsFloat)
			})
		}
	}

	r := loadResources(t, "resources:\n  db:\n    type: mysql\n")[0]
	require.Empty(t, r.Options["version"])
	require.Empty(t, r.VersionAsFloat)
}

func TestResourceVersionOnlyContainerized(t *testing.T) {
	tests := []struct {
		resource string
		version  string
		float    string
	}{
		{"type: mysql\n    provider: container", "8.0", "8"},
		{"type: rds-mysql", "8", ""},
		{"type: rds-postgres", "16.1", ""},
		{"type: elasticache-redis", "7", ""},
		{"type: mysql\n    provider: aws", "8", ""},
		{"type: redis\n    provider: aws", "8", ""},
		{"type: mysql\n    \"<<\": *aws", "8", ""},
		{"type: unknown", "8", ""},
	}

	for _, tt := range tests {
		t.Run(tt.resource, func(t *testing.T) {
			written := "8.0"
			if tt.version == "16.1" {
				written = "16.10"
			}
			if tt.version == "7" {
				written = "7.0"
			}

			r := loadResources(t, "x-aws: &aws\n  provider: aws\n"+versionManifest(tt.resource, written))[0]
			require.Equal(t, tt.version, r.Options["version"])
			require.Equal(t, tt.float, r.VersionAsFloat)
		})
	}
}

func TestResourceVersionOtherOptionsUnchanged(t *testing.T) {
	r := loadResources(t, "resources:\n  db:\n    type: mysql\n    options:\n      version: 8.0\n      storage: 10.0\n      encrypted: yes\n      1: 2.0\n")[0]
	require.Equal(t, map[string]string{"version": "8.0", "storage": "10", "encrypted": "true", "1": "2"}, r.Options)
}

func TestResourceVersionAliasesAndMerges(t *testing.T) {
	anchors := "x-db: &db\n  type: mysql\n  options:\n    version: 8.0\n    storage: 20\nx-opts: &opts\n  version: 8.0\n  storage: 20\nx-bad: &bad\n  options: none\nx-rds: &rds\n  class: db.t3.micro\n  storage: 50\n"

	tests := []struct {
		name     string
		resource string
		typ      string
		options  map[string]string
		float    string
	}{
		{"alias as the resource", "*db", "mysql", map[string]string{"version": "8.0", "storage": "20"}, "8"},
		{"alias as the options", "\n    type: mysql\n    options: *opts", "mysql", map[string]string{"version": "8.0", "storage": "20"}, "8"},
		{"merge as the resource", "\n    <<: *db", "", map[string]string{}, ""},
		{"merge in the options", "\n    type: mysql\n    options:\n      <<: *opts\n      storage: 5", "mysql", map[string]string{"storage": "5"}, ""},
		{"quoted merge in the options", "\n    type: mysql\n    options:\n      \"<<\": *opts\n      storage: 5", "mysql", map[string]string{"version": "8", "storage": "5"}, ""},
		{"quoted merge beside a version", "\n    type: mysql\n    options:\n      \"<<\": *rds\n      version: 8.0", "mysql", map[string]string{"version": "8.0", "class": "db.t3.micro", "storage": "50"}, "8"},
		{"quoted merge in rds options", "\n    type: rds-postgres\n    options:\n      \"<<\": *rds\n      version: \"16.4\"", "rds-postgres", map[string]string{"version": "16.4", "class": "db.t3.micro", "storage": "50"}, ""},
		{"merge the typed read rejects", "\n    <<: *bad\n    type: mysql\n    options:\n      version: 8.0", "mysql", map[string]string{"version": "8"}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := loadResources(t, anchors+"resources:\n  db: "+tt.resource+"\n")[0]
			require.Equal(t, "db", r.Name)
			require.Equal(t, tt.typ, r.Type)
			require.Equal(t, tt.options, r.Options)
			require.Equal(t, tt.float, r.VersionAsFloat)
		})
	}
}

func TestResourceVersionKeys(t *testing.T) {
	rs := loadResources(t, "resources:\n  1:\n    type: redis\n    options:\n      version: 7.0\n  db:\n    type: mysql\n    options:\n      version: 5.7\n  db:\n    type: mysql\n")
	require.Len(t, rs, 3)
	require.Equal(t, "7.0", rs[0].Options["version"])
	require.Equal(t, "5.7", rs[1].Options["version"])
	require.Empty(t, rs[1].VersionAsFloat)
	require.Empty(t, rs[2].Options["version"])
}

func TestResourcesAsSequenceStillLoad(t *testing.T) {
	require.Empty(t, loadResources(t, "resources: []\nservices:\n  web:\n    build: .\n"))
}

func TestResourceVersionAsFloatIsNotMarshalled(t *testing.T) {
	rs := loadResources(t, versionManifest("type: mysql", "8.0"))

	data, err := yaml.Marshal(rs)
	require.NoError(t, err)
	require.Equal(t, "db:\n  type: mysql\n  options:\n    version: \"8.0\"\n", string(data))
}
