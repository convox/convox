package rackparams

import "testing"

func TestLevenshtein(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"", "", 0},
		{"abc", "", 3},
		{"", "abc", 3},
		{"abc", "abc", 0},
		{"karpenter_enabled", "karpenter_enbled", 1},
		{"node_type", "node_tyoe", 1},
		{"tags", "tgas", 2},
		{"idle_timeout", "banana", 12},
	}
	for _, tt := range tests {
		t.Run(tt.a+"_"+tt.b, func(t *testing.T) {
			got := levenshtein(tt.a, tt.b)
			if got != tt.want {
				t.Errorf("levenshtein(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func TestSuggestParam(t *testing.T) {
	known := map[string]bool{
		"karpenter_enabled": true,
		"node_type":         true,
		"idle_timeout":      true,
		"tags":              true,
	}
	tests := []struct {
		key  string
		want string
	}{
		{"karpenter_enbled", "karpenter_enabled"},
		{"node_tyoe", "node_type"},
		{"tgas", "tags"},
		{"banana", ""},
		{"idle_timeoutt", "idle_timeout"},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			got := suggestParam(tt.key, known)
			if got != tt.want {
				t.Errorf("suggestParam(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}
