package k8s

import (
	"testing"

	"github.com/convox/convox/pkg/options"
	"github.com/stretchr/testify/assert"
)

const doNotDisrupt = "karpenter.sh/do-not-disrupt"

func TestProcessRun_SandboxPodIsNotConsolidatedAway(t *testing.T) {
	p, kk := sandboxHostProvider(t)

	pod := runAndGetPod(t, p, kk, sandboxHostApp, "sbx", sandboxRunOptions())

	assert.Equal(t, "true", pod.Annotations[doNotDisrupt])
}

func TestProcessRun_SandboxKeepsTheCallersDisruptionAnnotation(t *testing.T) {
	p, kk := sandboxHostProvider(t)

	opts := sandboxRunOptions()
	opts.Annotations = options.String(doNotDisrupt + "=30m")
	pod := runAndGetPod(t, p, kk, sandboxHostApp, "sbx", opts)

	assert.Equal(t, "30m", pod.Annotations[doNotDisrupt])
}

func TestProcessRun_OrdinaryRunGetsNoDisruptionAnnotation(t *testing.T) {
	p, kk := sandboxHostProvider(t)

	opts := sandboxRunOptions()
	opts.Labels = nil
	pod := runAndGetPod(t, p, kk, sandboxHostApp, "sbx", opts)

	assert.NotContains(t, pod.Annotations, doNotDisrupt)
}
