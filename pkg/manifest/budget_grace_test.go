package manifest_test

import (
	"testing"

	"github.com/convox/convox/pkg/manifest"
	"github.com/stretchr/testify/require"
)

func TestValidateBudget_ShutdownGracePeriodWarns(t *testing.T) {
	const warning = "WARNING: budget.shutdownGracePeriod in convox.yml has no effect; auto-shutdown uses each service's termination.grace\n"

	for _, tc := range []struct {
		name, budget, stderr, err string
	}{
		{name: "set", budget: "shutdownGracePeriod: 20s", stderr: warning},
		{name: "not set", budget: "notifyBeforeMinutes: 10"},
		{name: "out of range", budget: "shutdownGracePeriod: 2h", stderr: warning, err: "must be between 0s and 1h"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := manifest.Load([]byte("services:\n  api:\n    image: example/api:latest\nbudget:\n  "+tc.budget+"\n"), map[string]string{})
			require.NoError(t, err)

			var verr error
			stderr := captureStderr(t, func() { verr = m.Validate() })

			require.Equal(t, tc.stderr, stderr)
			if tc.err == "" {
				require.NoError(t, verr)
			} else {
				require.ErrorContains(t, verr, tc.err)
			}
		})
	}
}
