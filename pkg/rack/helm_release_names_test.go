package rack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConvoxHelmReleasesCoversAwsModules(t *testing.T) {
	allow := convoxHelmReleases("myrack")

	files, err := filepath.Glob("../../terraform/*/aws/*.tf")
	require.NoError(t, err)

	found := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		require.NoError(t, err)

		for _, m := range helmReleaseResource.FindAllStringSubmatch(string(data), -1) {
			require.Contains(t, allow, strings.ReplaceAll(m[1], "_", "-"), f)
			found++
		}
	}

	require.NotZero(t, found)
}
