package k8s

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAppObjectKey(t *testing.T) {
	tests := []struct {
		Address string
		Key     string
		Ok      bool
	}{
		{Address: "object://app1/build/BUILD1/logs", Key: "/build/BUILD1/logs", Ok: true},
		{Address: "object://app1/tmp/a..b.tgz", Key: "/tmp/a..b.tgz", Ok: true},
		{Address: ""},
		{Address: "https://app1/x"},
		{Address: "object:app1/x"},
		{Address: "object:///app1/x"},
		{Address: "object://app2/x"},
		{Address: "object://APP1/x"},
		{Address: "object://app1:80/x"},
		{Address: "object://app2@app1/x"},
		{Address: "object://app1@app2/x"},
		{Address: "object://app1/../app2/x"},
		{Address: "object://app1/a/.."},
		{Address: "object://app1/%2e%2e/app2/x"},
		{Address: "object://app1/..%2fapp2/x"},
		{Address: "object://app1/%zz"},
	}

	for _, test := range tests {
		t.Run(test.Address, func(t *testing.T) {
			key, ok := appObjectKey("app1", test.Address)
			require.Equal(t, test.Ok, ok)
			if ok {
				require.Equal(t, test.Key, key)
			}
		})
	}
}
