package manifest

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func requireLabelErrors(t *testing.T, got, want []string) {
	t.Helper()

	require.Len(t, got, len(want), strings.Join(got, "\n"))
	for i := range want {
		require.True(t, strings.HasPrefix(got[i], want[i]), "got %q, want prefix %q", got[i], want[i])
	}
}

func TestValidateLabelsService(t *testing.T) {
	long := strings.Repeat("a", 64)

	for _, c := range []struct {
		name   string
		labels Labels
		errs   []string
	}{
		{name: "valid", labels: Labels{"team": "web", "example.com/team": "web", "empty": ""}},
		{name: "value with colon and quote", labels: Labels{"qa-note": `a: b"c`}, errs: []string{`service web: label qa-note value "a: b\"c" is not a valid Kubernetes label value: a valid label must`}},
		{name: "value too long", labels: Labels{"note": long}, errs: []string{`service web: label note value "` + long + `" is not a valid Kubernetes label value: must be no more than 63`}},
		{name: "key with a space", labels: Labels{"my label": "x"}, errs: []string{`service web: label key "my label" is not a valid Kubernetes label key: name part`}},
		{name: "key name too long", labels: Labels{long: "x"}, errs: []string{`service web: label key "` + long + `" is not a valid Kubernetes label key: name part must be no more than 63`}},
		{name: "trailing space on key", labels: Labels{"team ": "web"}},
		{name: "trailing whitespace yamlScalar trims on key", labels: Labels{"a\t": "web", "b\r\n": "web", "c\u0085": "web", "d\u2028": "web", "e\u2029": "web"}},
		{name: "trailing nbsp on key", labels: Labels{"team\u00a0": "web"}, errs: []string{`service web: label key "team\u00a0" is not a valid Kubernetes label key: `}},
		{name: "leading space on key", labels: Labels{" team": "web"}, errs: []string{`service web: label key " team" is not a valid Kubernetes label key: `}},
		{name: "bad labels in key order", labels: Labels{"cc": "a b", "bb": "c d", "aa": "e f"}, errs: []string{`service web: label aa value "e f" is not`, `service web: label bb value "c d" is not`, `service web: label cc value "a b" is not`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := []string{}
			for _, err := range (&Manifest{Services: Services{{Name: "web", Labels: c.labels}}}).validateLabels() {
				got = append(got, err.Error())
			}
			requireLabelErrors(t, got, c.errs)
		})
	}
}

func TestValidateLabelsTopLevel(t *testing.T) {
	for _, c := range []struct {
		name string
		yaml string
		errs []string
	}{
		{
			name: "reported once across services",
			yaml: "labels:\n  qa-note: a b\nservices:\n  web:\n    port: 5000\n  worker:\n    port: 5001\n",
			errs: []string{`label qa-note value "a b" is not a valid Kubernetes label value: `},
		},
		{
			name: "service repeating the pair",
			yaml: "labels:\n  qa-note: a b\nservices:\n  web:\n    port: 5000\n    labels:\n      qa-note: a b\n",
			errs: []string{`label qa-note value "a b" is not a valid Kubernetes label value: `},
		},
		{
			name: "valid service override",
			yaml: "labels:\n  qa-note: a b\nservices:\n  web:\n    port: 5000\n    labels:\n      qa-note: ok\n",
			errs: []string{`label qa-note value "a b" is not a valid Kubernetes label value: `},
		},
		{
			name: "invalid service override",
			yaml: "labels:\n  qa-note: ok\nservices:\n  web:\n    port: 5000\n    labels:\n      qa-note: a b\n  worker:\n    port: 5001\n",
			errs: []string{`service web: label qa-note value "a b" is not a valid Kubernetes label value: `},
		},
		{
			name: "valid",
			yaml: "labels:\n  team: web\nservices:\n  web:\n    port: 5000\n    labels:\n      tier: front\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, err := Load([]byte(c.yaml), map[string]string{})
			require.NoError(t, err)

			got := []string{}
			if err := m.Validate(); err != nil {
				got = strings.Split(strings.TrimPrefix(err.Error(), "validation errors:\n"), "\n")
			}
			requireLabelErrors(t, got, c.errs)
		})
	}
}

func TestValidateLabelsError(t *testing.T) {
	require.NoError(t, (&Manifest{Labels: Labels{"team": "web"}, Services: Services{{Name: "web", Labels: Labels{"tier": "front"}}}}).ValidateLabels())

	err := (&Manifest{Labels: Labels{"a": "b c"}, Services: Services{{Name: "web", Labels: Labels{"d": "e f"}}}}).ValidateLabels()
	require.Error(t, err)

	lines := strings.Split(err.Error(), "\n")
	requireLabelErrors(t, lines, []string{"validation errors:", `label a value "b c" is not`, `service web: label d value "e f" is not`})
}
