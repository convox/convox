package cli

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReleaseBinary(t *testing.T) {
	for _, tt := range []struct {
		goos, goarch, want string
	}{
		{"linux", "amd64", "convox-linux"},
		{"linux", "arm64", "convox-linux-arm64"},
		{"darwin", "amd64", "convox-macos"},
		{"darwin", "arm64", "convox-macos-arm64"},
	} {
		binary, err := releaseBinary(tt.goos, tt.goarch)
		require.NoError(t, err)
		require.Equal(t, tt.want, binary)
	}

	_, err := releaseBinary("windows", "amd64")
	require.EqualError(t, err, "unknown platform: windows")
}
