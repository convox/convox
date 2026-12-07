package k8s

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func nameGeneratedPods(kk *fake.Clientset) {
	n := 0
	kk.PrependReactor("create", "pods", func(a k8stesting.Action) (bool, runtime.Object, error) {
		if create, ok := a.(k8stesting.CreateAction); ok {
			if pd, ok := create.GetObject().(*ac.Pod); ok && pd.Name == "" {
				n++
				pd.Name = fmt.Sprintf("%sp%04d", pd.GenerateName, n)
			}
		}
		return false, nil, nil
	})
}

func policyGroup(podName string) string {
	return podName[:strings.LastIndex(podName, "-")]
}

func TestProcessRun_SandboxPodSharesItsPolicyGroupWithNoOtherPod(t *testing.T) {
	p, kk := sandboxHostProvider(t)
	nameGeneratedPods(kk)

	plain := sandboxRunOptions()
	plain.Labels = nil

	ordinary := runAndGetPod(t, p, kk, sandboxHostApp, "sbx", plain)
	first := runAndGetPod(t, p, kk, sandboxHostApp, "sbx", sandboxRunOptions())
	second := runAndGetPod(t, p, kk, sandboxHostApp, "sbx", sandboxRunOptions())

	assert.Equal(t, "sbx", policyGroup(ordinary.Name), "an ordinary run keeps its name")
	assert.True(t, strings.HasPrefix(first.Name, "sbx-"), first.Name)
	assert.NotEqual(t, policyGroup(ordinary.Name), policyGroup(first.Name), "a sandbox must not pick up the rules of an ordinary run")
	assert.NotEqual(t, policyGroup(first.Name), policyGroup(second.Name), "a sandbox must not pick up the egress rules of another sandbox")
}

func TestSandboxPodGenerateName_LongServiceKeepsTheUniqueSegment(t *testing.T) {
	service := strings.Repeat("s", 63)

	first, err := sandboxPodGenerateName(service)
	require.NoError(t, err)
	second, err := sandboxPodGenerateName(service)
	require.NoError(t, err)

	assert.LessOrEqual(t, len(first), maxGenerateName, "the API server cuts a longer generateName, and the cut would take the unique segment")
	assert.True(t, strings.HasSuffix(first, "-"), first)
	assert.NotEqual(t, first, second)

	dotted, err := sandboxPodGenerateName(strings.Repeat("s", 43) + ".example")
	require.NoError(t, err)
	assert.NotContains(t, dotted, ".-", "a name segment cannot start with a dash")
}
