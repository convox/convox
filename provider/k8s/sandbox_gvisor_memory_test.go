package k8s

import (
	"testing"

	"github.com/convox/convox/pkg/options"
	"github.com/stretchr/testify/assert"
)

func TestProcessRun_GvisorRunGetsAMemoryLimit(t *testing.T) {
	cases := map[string]struct {
		class       string
		memory      *int
		memoryLimit *int
		want        string
	}{
		"gvisor, no memory":      {class: "gvisor", want: "1Gi"},
		"gvisor, memory request": {class: "gvisor", memory: options.Int(512), want: "512Mi"},
		"gvisor, memory limit":   {class: "gvisor", memoryLimit: options.Int(2048), want: "2Gi"},
		"other runtime class":    {class: "kata"},
		"no runtime class":       {},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p, kk := sandboxHostProvider(t)
			p.SandboxRuntimeClasses = []string{"gvisor", "kata"}
			opts := sandboxRunOptions()
			opts.Memory = tc.memory
			opts.MemoryLimit = tc.memoryLimit
			if tc.class != "" {
				opts.RuntimeClass = options.String(tc.class)
			}

			limit, ok := runAndGetPod(t, p, kk, sandboxHostApp, "sbx", opts).Spec.Containers[0].Resources.Limits["memory"]

			if tc.want == "" {
				assert.False(t, ok, "memory limit %s", limit.String())
				return
			}
			assert.Equal(t, tc.want, limit.String())
		})
	}
}
