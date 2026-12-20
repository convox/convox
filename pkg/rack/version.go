package rack

import (
	"strconv"
	"strings"
)

// VersionLessThan reports whether release a is lower than release b, reading 3.26.3rc1 as 3.26.3.
func VersionLessThan(a, b string) bool {
	va, ok := parseReleaseNumbers(a)
	if !ok {
		return false
	}

	vb, ok := parseReleaseNumbers(b)
	if !ok {
		return false
	}

	for i := range va {
		if va[i] != vb[i] {
			return va[i] < vb[i]
		}
	}

	return false
}

func parseReleaseNumbers(v string) ([3]int, bool) {
	var nums [3]int

	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}

	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return nums, false
	}

	if i := strings.Index(parts[2], "rc"); i > 0 {
		parts[2] = parts[2][:i]
	}

	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nums, false
		}
		nums[i] = n
	}

	return nums, true
}
