package rack

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestVersionLessThan(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"3.26.2", "3.26.3", true},
		{"3.26.2rc1", "3.26.3", true},
		{"3.26.2-rc1", "3.26.3", true},
		{"3.26.3rc1", "3.26.3", false},
		{"3.26.3", "3.26.3rc2", false},
		{"3.26.10", "3.26.3", false},
		{"3.25.14", "3.26.3", true},
		{"3.26", "3.26.3", false},
		{"dev", "3.26.3", false},
		{"20250101000000", "3.26.3", false},
		{"", "3.26.3", false},
		{"3.26.rc1", "3.26.3", false},
	} {
		t.Run(tt.a+"_"+tt.b, func(t *testing.T) {
			assert.Equal(t, tt.want, VersionLessThan(tt.a, tt.b))
		})
	}
}
