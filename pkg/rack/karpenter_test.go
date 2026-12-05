package rack

import (
	"context"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

const (
	karpenterTestRegion = "eu-west-2"

	instanceWorkload = `{"id":"i-1","tags":[{"Key":"karpenter.sh/nodepool","Value":"workload"},{"Key":"eks:eks-cluster-name","Value":"myrack"}]}`
)

type karpenterFixture struct {
	t         *testing.T
	mu        sync.Mutex
	events    []string
	patches   []string
	describe  []string
	terminate func() error
}

func (f *karpenterFixture) record(event string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, event)
}

func (f *karpenterFixture) aws(_ context.Context, region string, args ...string) ([]byte, error) {
	assert.Equal(f.t, karpenterTestRegion, region)

	call := strings.Join(args[:2], " ")
	f.record("aws " + strings.Join(args, " "))

	switch call {
	case "ec2 describe-instances":
		out := "[]"
		if len(f.describe) > 0 {
			out = f.describe[0]
			f.describe = f.describe[1:]
		}
		return []byte(out), nil
	case "ec2 terminate-instances":
		if f.terminate != nil {
			return nil, f.terminate()
		}
		return []byte("{}"), nil
	}

	f.t.Fatalf("unexpected aws call: %v", args)
	return nil, nil
}

type karpenterSetup struct {
	ready   bool
	stuck   bool
	missing bool
}

func newKarpenterCleanup(t *testing.T, setup karpenterSetup, objs ...runtime.Object) (karpenterCleanup, *karpenterFixture, *strings.Builder) {
	t.Helper()

	f := &karpenterFixture{t: t}

	orig := awsCLI
	awsCLI = f.aws
	t.Cleanup(func() { awsCLI = orig })

	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		karpenterNodePools.gvr:      "NodePoolList",
		karpenterNodeClaims.gvr:     "NodeClaimList",
		karpenterEC2NodeClasses.gvr: "EC2NodeClassList",
	}, objs...)

	if setup.stuck {
		dyn.PrependReactor("delete", "*", func(clienttesting.Action) (bool, runtime.Object, error) {
			return true, nil, nil
		})
	}

	if setup.missing {
		dyn.PrependReactor("list", "*", func(a clienttesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewNotFound(a.GetResource().GroupResource(), "")
		})
	}

	dyn.PrependReactor("*", "*", func(a clienttesting.Action) (bool, runtime.Object, error) {
		f.record(a.GetVerb() + " " + a.GetResource().Resource)
		if p, ok := a.(clienttesting.PatchAction); ok {
			f.mu.Lock()
			f.patches = append(f.patches, string(p.GetPatch()))
			f.mu.Unlock()
		}
		return false, nil, nil
	})

	kube := kubefake.NewSimpleClientset()
	if setup.ready {
		kube = kubefake.NewSimpleClientset(&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "karpenter", Namespace: "kube-system"},
			Status:     appsv1.DeploymentStatus{ReadyReplicas: 1},
		})
	}

	out := &strings.Builder{}

	return karpenterCleanup{dyn: dyn, kube: kube, cluster: "myrack", region: karpenterTestRegion, out: out}, f, out
}

func karpenterObject(kind karpenterKind, objectKind, name string, stuck bool) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetAPIVersion(kind.gvr.GroupVersion().String())
	u.SetKind(objectKind)
	u.SetName(name)

	if stuck {
		now := metav1.Now()
		u.SetDeletionTimestamp(&now)
		u.SetFinalizers([]string{"karpenter.sh/termination"})
	}

	return u
}

func karpenterObjects(stuck bool) []runtime.Object {
	return []runtime.Object{
		karpenterObject(karpenterNodePools, "NodePool", "workload", stuck),
		karpenterObject(karpenterNodeClaims, "NodeClaim", "workload-abc", stuck),
		karpenterObject(karpenterEC2NodeClasses, "EC2NodeClass", "workload", stuck),
	}
}

func shortKarpenterWait(t *testing.T, interval, budget time.Duration) {
	t.Helper()

	origInterval, origBudget := karpenterCleanupInterval, karpenterCleanupBudget
	karpenterCleanupInterval, karpenterCleanupBudget = interval, budget
	t.Cleanup(func() { karpenterCleanupInterval, karpenterCleanupBudget = origInterval, origBudget })
}

const (
	describeInstances  = "aws ec2 describe-instances --filters Name=tag-key,Values=karpenter.sh/nodepool Name=tag:eks:eks-cluster-name,Values=myrack Name=instance-state-name,Values=pending,running,stopping,stopped --query Reservations[].Instances[].{id:InstanceId,tags:Tags} --output json"
	terminateWorkload  = "aws ec2 terminate-instances --instance-ids i-1"
	finalizersReleased = `{"metadata":{"finalizers":null}}`
)

func TestKarpenterCleanupControllerReady(t *testing.T) {
	k, f, out := newKarpenterCleanup(t, karpenterSetup{ready: true}, karpenterObjects(false)...)
	f.describe = []string{"[" + instanceWorkload + "]", "[]"}

	require.NoError(t, k.run(context.Background()))

	assert.Equal(t, []string{
		"list nodepools",
		"delete nodepools",
		describeInstances,
		terminateWorkload,
		"list nodeclaims",
		"delete nodeclaims",
		"list ec2nodeclasses",
		"delete ec2nodeclasses",
		"list nodepools",
		"list nodeclaims",
		"list ec2nodeclasses",
		describeInstances,
		"list nodepools",
		"list nodeclaims",
		"list ec2nodeclasses",
	}, f.events)
	assert.Empty(t, f.patches)
	assert.Equal(t, "NOTICE: terminated Karpenter instances before uninstall: i-1\n", out.String())
}

func TestKarpenterCleanupReleasesWithoutController(t *testing.T) {
	k, f, out := newKarpenterCleanup(t, karpenterSetup{stuck: true}, karpenterObjects(true)...)

	require.NoError(t, k.run(context.Background()))

	assert.Equal(t, []string{
		"list nodepools",
		describeInstances,
		"list nodeclaims",
		"list ec2nodeclasses",
		describeInstances,
		"list nodepools",
		"patch nodepools",
		"list nodeclaims",
		"patch nodeclaims",
		"list ec2nodeclasses",
		"patch ec2nodeclasses",
	}, f.events)
	assert.Equal(t, []string{finalizersReleased, finalizersReleased, finalizersReleased}, f.patches)
	assert.Equal(t, "NOTICE: released Karpenter resources the controller did not finalize: nodepool/workload, nodeclaim/workload-abc, ec2nodeclass/workload\n", out.String())
}

func TestKarpenterCleanupReleasesAfterBudget(t *testing.T) {
	shortKarpenterWait(t, 10*time.Millisecond, 30*time.Millisecond)

	k, f, out := newKarpenterCleanup(t, karpenterSetup{ready: true, stuck: true}, karpenterObjects(true)...)

	require.NoError(t, k.run(context.Background()))

	assert.Len(t, f.patches, 3)
	assert.Contains(t, out.String(), "NOTICE: released Karpenter resources the controller did not finalize: ")
}

func TestKarpenterCleanupKeepsFinalizersWhenTerminateFails(t *testing.T) {
	k, f, out := newKarpenterCleanup(t, karpenterSetup{stuck: true}, karpenterObjects(true)...)
	f.describe = []string{"[]", "[" + instanceWorkload + "]"}
	f.terminate = func() error { return errors.New("UnauthorizedOperation") }

	err := k.run(context.Background())

	require.ErrorIs(t, err, errKarpenterTerminate)
	assert.Contains(t, err.Error(), "UnauthorizedOperation")
	assert.Empty(t, f.patches)
	assert.Empty(t, out.String())
}

func TestKarpenterCleanupMissingCRDs(t *testing.T) {
	k, f, out := newKarpenterCleanup(t, karpenterSetup{missing: true})
	f.describe = []string{"[" + instanceWorkload + "]", "[]"}

	require.NoError(t, k.run(context.Background()))

	assert.Contains(t, f.events, terminateWorkload)
	assert.Empty(t, f.patches)
	assert.Equal(t, "NOTICE: terminated Karpenter instances before uninstall: i-1\n", out.String())
}

func TestKarpenterCleanupDeletesBeforeReleasing(t *testing.T) {
	np := karpenterObject(karpenterNodePools, "NodePool", "workload", false)
	np.SetFinalizers([]string{"karpenter.sh/termination"})

	k, f, _ := newKarpenterCleanup(t, karpenterSetup{stuck: true}, np)

	require.NoError(t, k.run(context.Background()))

	assert.Equal(t, []string{
		"list nodepools",
		"delete nodepools",
		describeInstances,
		"list nodeclaims",
		"list ec2nodeclasses",
		describeInstances,
		"list nodepools",
		"delete nodepools",
		"patch nodepools",
		"list nodeclaims",
		"list ec2nodeclasses",
	}, f.events)
}

func TestKarpenterCleanupTerminatesOnlyTaggedInstances(t *testing.T) {
	k, f, _ := newKarpenterCleanup(t, karpenterSetup{})
	f.describe = []string{"[" + strings.Join([]string{
		instanceWorkload,
		`{"id":"i-2","tags":[{"Key":"karpenter.sh/nodepool","Value":"workload"},{"Key":"eks:eks-cluster-name","Value":"otherrack"}]}`,
		`{"id":"i-3","tags":[{"Key":"eks:eks-cluster-name","Value":"myrack"}]}`,
		`{"id":"i-4","tags":null}`,
	}, ",") + "]", "[]"}

	require.NoError(t, k.run(context.Background()))

	var terminated []string
	for _, e := range f.events {
		if strings.HasPrefix(e, "aws ec2 terminate-instances") {
			terminated = append(terminated, e)
		}
	}
	assert.Equal(t, []string{terminateWorkload}, terminated)
}

func stubAWS(t *testing.T, fn func(region string, args ...string) ([]byte, error)) {
	t.Helper()

	orig := awsCLI
	awsCLI = func(_ context.Context, region string, args ...string) ([]byte, error) {
		return fn(region, args...)
	}
	t.Cleanup(func() { awsCLI = orig })
}

func TestCleanupKarpenterGate(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider string
		vars     map[string]string
	}{
		{"karpenter off", "aws", map[string]string{"karpenter_auth_mode": "false", "karpenter_enabled": "false", "region": "us-east-2"}},
		{"other provider", "gcp", map[string]string{"karpenter_auth_mode": "true", "karpenter_enabled": "true"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubAWS(t, func(_ string, args ...string) ([]byte, error) {
				t.Errorf("unexpected aws call: %v", args)
				return nil, errors.New("unexpected")
			})

			root := t.TempDir()
			writeRackVars(t, root, "myrack", tc.vars)

			var warning string
			out := withTerraform(t, root, "myrack", func(t *testing.T, tf Terraform) {
				tf.provider = tc.provider
				warning = tf.cleanupKarpenter()
			})

			assert.Empty(t, warning)
			assert.Empty(t, out)
		})
	}
}

func TestCleanupKarpenterUnknownProviderMissingCluster(t *testing.T) {
	t.Setenv("AWS_REGION", "eu-west-1")

	var calls [][]string
	stubAWS(t, func(region string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string{region}, args...))
		return nil, errors.New("exit status 254: An error occurred (ResourceNotFoundException) when calling the DescribeCluster operation: No cluster found for name: myrack.")
	})

	root := t.TempDir()
	writeRackVars(t, root, "myrack", map[string]string{"karpenter_enabled": "True"})

	var warning string
	out := withTerraform(t, root, "myrack", func(t *testing.T, tf Terraform) {
		tf.provider = "unknown"
		warning = tf.cleanupKarpenter()
	})

	assert.Equal(t, [][]string{{"us-east-1", "eks", "describe-cluster", "--name", "myrack", "--output", "json"}}, calls)
	assert.Empty(t, warning)
	assert.Empty(t, out)
}

func TestUninstallCleansUpKarpenterBeforeDestroy(t *testing.T) {
	t.Setenv("KUBECONFIG", "/tmp/original")

	var calls []string

	stubAWS(t, func(_ string, args ...string) ([]byte, error) {
		calls = append(calls, "aws "+strings.Join(args[:2], " "))
		return nil, errors.New("exit status 255: Could not connect to the endpoint URL")
	})

	stubTerraform(t, func(_, stderr io.Writer, args ...string) error {
		calls = append(calls, args[0]+" KUBECONFIG="+os.Getenv("KUBECONFIG"))
		if args[0] == "destroy" {
			fmt.Fprintln(stderr, "destroy-output")
		}
		return nil
	})

	root := t.TempDir()
	writeRackVars(t, root, "myrack", map[string]string{"karpenter_auth_mode": "true", "karpenter_enabled": "true", "region": "us-east-2"})

	var err error
	out := withTerraform(t, root, "myrack", func(t *testing.T, tf Terraform) {
		err = tf.Uninstall()
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"init KUBECONFIG=/tmp/original", "aws eks describe-cluster", "destroy KUBECONFIG=" + os.DevNull}, calls)
	assert.Equal(t, "destroy-output\nWARNING: could not clean up Karpenter before uninstall: exit status 255: Could not connect to the endpoint URL\n", out)
}

func TestCleanupKarpenterWarningOmitsPrivateHostError(t *testing.T) {
	assert.Equal(t, "WARNING: could not clean up Karpenter before uninstall\n",
		karpenterCleanupWarning(errors.New("Get \"https://console/proxy/rid/private/eks/apis\": EOF"), map[string]string{"private_eks_host": "https://console/proxy/rid/private/eks/"}))
	assert.Equal(t, "WARNING: could not terminate Karpenter instances before uninstall: denied\n",
		karpenterCleanupWarning(fmt.Errorf("%w: %v", errKarpenterTerminate, "denied"), map[string]string{"private_eks_host": "https://console/proxy/rid/private/eks/"}))
}

func TestCleanupKarpenterDefaultRegion(t *testing.T) {
	t.Setenv("AWS_REGION", "eu-west-1")

	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()

	ca := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))

	regions := map[string]string{}
	described := false

	stubAWS(t, func(region string, args ...string) ([]byte, error) {
		call := args[0] + " " + args[1]
		regions[call] = region

		switch call {
		case "eks describe-cluster":
			return []byte(fmt.Sprintf(`{"cluster":{"endpoint":%q,"certificateAuthority":{"data":%q}}}`, srv.URL, ca)), nil
		case "eks get-token":
			return []byte(`{"status":{"token":"k8s-aws-v1.token"}}`), nil
		case "ec2 describe-instances":
			if described {
				return []byte("[]"), nil
			}
			described = true
			return []byte("[" + instanceWorkload + "]"), nil
		}

		return []byte("{}"), nil
	})

	root := t.TempDir()
	writeRackVars(t, root, "myrack", map[string]string{"karpenter_auth_mode": "true"})

	var warning string
	out := withTerraform(t, root, "myrack", func(t *testing.T, tf Terraform) {
		tf.provider = "unknown"
		warning = tf.cleanupKarpenter()
	})

	assert.Equal(t, map[string]string{
		"eks describe-cluster":    "us-east-1",
		"eks get-token":           "us-east-1",
		"ec2 describe-instances":  "us-east-1",
		"ec2 terminate-instances": "us-east-1",
	}, regions)
	assert.Empty(t, warning)
	assert.Equal(t, "NOTICE: terminated Karpenter instances before uninstall: i-1\n", out)
}
