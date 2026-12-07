package k8s

import (
	"testing"

	afake "github.com/convox/convox/pkg/atom/pkg/client/clientset/versioned/fake"
	"github.com/stretchr/testify/require"
)

func TestUpdateNamespace_AtomWithNoVersionReadsNone(t *testing.T) {
	fa := afake.NewSimpleClientset()
	a := testAtomController(fa)

	a.updateNamespace(testAtom("Running", ""))

	for _, act := range fa.Actions() {
		require.NotEqual(t, "atomversions", act.GetResource().Resource, "an empty version name is a failed read and an error line")
	}
}
