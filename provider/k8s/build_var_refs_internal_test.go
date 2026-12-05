package k8s

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/convox/convox/pkg/options"
	shellquote "github.com/kballard/go-shellquote"
	"github.com/stretchr/testify/require"
)

// kubeExpand mirrors Expand in k8s.io/kubernetes/third_party/forked/golang/expansion.
func kubeExpand(input string, env map[string]string) string {
	var buf strings.Builder

	checkpoint := 0

	for cursor := 0; cursor < len(input); cursor++ {
		if input[cursor] == '$' && cursor+1 < len(input) {
			buf.WriteString(input[checkpoint:cursor])

			read, isVar, advance := kubeReadVariable(input[cursor+1:])

			switch v, ok := env[read]; {
			case isVar && ok:
				buf.WriteString(v)
			case isVar:
				buf.WriteString("$(" + read + ")")
			default:
				buf.WriteString(read)
			}

			cursor += advance
			checkpoint = cursor + 1
		}
	}

	return buf.String() + input[checkpoint:]
}

func kubeReadVariable(input string) (string, bool, int) {
	r, size := utf8.DecodeRuneInString(input)

	switch r {
	case '$':
		return input[0:size], false, size
	case '(':
		for i := 1; i < len(input); i++ {
			if input[i] == ')' {
				return input[1:i], true, i + 1
			}
		}

		return "$(", false, 1
	default:
		return "$" + string(r), false, size
	}
}

var (
	varRefsPodEnv = map[string]string{
		"BUILD_AUTH": `{"registry":{"Username":"u","Password":"registry-secret"}}`,
		"BUILD_ID":   "B123",
		"RACK_URL":   "rack-url-secret",
	}
	varRefsVisibleEnv = map[string]string{"BUILD_ID": "B123"}
)

func requireVarRefsHidden(t *testing.T, p *Provider, in string) {
	t.Helper()

	got := kubeExpand(p.escapeVarRefs(in), varRefsPodEnv)

	require.Equal(t, kubeExpand(in, varRefsVisibleEnv), got, "input %q", in)
	require.NotContains(t, got, "secret", "input %q", in)
}

func TestEscapeVarRefs(t *testing.T) {
	p := &Provider{}

	exact := map[string]string{
		"$(RACK_URL)":       "$$(RACK_URL)",
		"$(BUILD_AUTH)":     "$$(BUILD_AUTH)",
		"$$(RACK_URL)":      "$$(RACK_URL)",
		"$$$(RACK_URL)":     "$$$$(RACK_URL)",
		"a$(RACK_URL)b$(X)": "a$$(RACK_URL)b$(X)",
		"$(BUILD_ID)":       "$(BUILD_ID)",
		"$(RACK_URL":        "$(RACK_URL",
		"$( RACK_URL)":      "$( RACK_URL)",
		"$(A$(RACK_URL)":    "$(A$(RACK_URL)",
		"$()$(RACK_URL)":    "$()$$(RACK_URL)",
		"$é$(BUILD_AUTH)$":  "$é$$(BUILD_AUTH)$",
		"plain":             "plain",
		"a$$b":              "a$$b",
		"$":                 "$",
		"":                  "",
		"h/p$w/$(ID)":       "h/p$w/$(ID)",
	}

	for in, out := range exact {
		require.Equal(t, out, p.escapeVarRefs(in), "input %q", in)
		requireVarRefsHidden(t, p, in)
	}
}

func TestEscapeVarRefsMatchesKubernetesExpansion(t *testing.T) {
	p := &Provider{}

	tokens := []string{"$", "(", ")", "RACK_URL", "BUILD_AUTH", "BUILD_ID", "x"}

	var walk func(prefix string, depth int)
	walk = func(prefix string, depth int) {
		requireVarRefsHidden(t, p, prefix)

		if depth == 0 {
			return
		}

		for _, tk := range tokens {
			walk(prefix+tk, depth-1)
		}
	}

	walk("", 6)
}

func TestEscapeVarRefsUnterminatedReferences(t *testing.T) {
	in := "X=" + strings.Repeat("$(", 2<<20)

	start := time.Now()

	require.Equal(t, in, (&Provider{}).escapeVarRefs(in))
	require.Less(t, time.Since(start), 5*time.Second)
}

func TestEscapeVarRefsTid(t *testing.T) {
	p := &Provider{FeatureGates: map[string]bool{options.FeatureGateTid: true}}

	require.Equal(t, "X=$$(BUILD_ID) $$$$ $$(RACK_URL)", p.escapeVarRefs("X=$(BUILD_ID) $$ $(RACK_URL)"))
}

func TestEscapeBuildCommand(t *testing.T) {
	p := &Provider{}

	cmd, err := p.escapeBuildCommand(`build -cache true -build-args X=$\(RACK_URL) -build-args Q="a b" -build-args Y=$(BUILD_ID)`)
	require.NoError(t, err)

	words, err := shellquote.Split(cmd)
	require.NoError(t, err)
	require.Equal(t, []string{"build", "-cache", "true", "-build-args", "X=$$(RACK_URL)", "-build-args", "Q=a b", "-build-args", "Y=$(BUILD_ID)"}, words)

	_, err = p.escapeBuildCommand(`build -build-args X="unterminated`)
	require.Error(t, err)

	p.FeatureGates = map[string]bool{options.FeatureGateTid: true}

	cmd, err = p.escapeBuildCommand(`build -build-args X=$\(RACK_URL) -build-args Q="a $b"`)
	require.NoError(t, err)
	require.Equal(t, `build -build-args X=$$\(RACK_URL) -build-args Q="a $$b"`, cmd)
}

func TestEscapeBuildCommandMatchesKubernetesExpansion(t *testing.T) {
	p := &Provider{}

	tokens := []string{"$", "(", ")", "RACK_URL", `"`, "'", `\`, " ", "x"}

	var walk func(cmd string, depth int)
	walk = func(cmd string, depth int) {
		before, splitErr := shellquote.Split(cmd)

		escaped, err := p.escapeBuildCommand(cmd)
		if splitErr != nil {
			require.Error(t, err, "command %q", cmd)
		} else {
			require.NoError(t, err, "command %q", cmd)

			after, err := shellquote.Split(escaped)
			require.NoError(t, err, "command %q", cmd)
			require.Len(t, after, len(before), "command %q", cmd)

			for i := range before {
				require.Equal(t, kubeExpand(before[i], varRefsVisibleEnv), kubeExpand(after[i], varRefsPodEnv), "command %q word %d", cmd, i)
			}
		}

		if depth == 0 {
			return
		}

		for _, tk := range tokens {
			walk(cmd+tk, depth-1)
		}
	}

	walk("", 6)
}
