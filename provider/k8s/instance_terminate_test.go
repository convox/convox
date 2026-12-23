package k8s

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/convox/convox/pkg/mock"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const (
	terminateNamespace = "rack1-system"
	terminateNode      = "node1"
)

type terminateLab struct {
	mock.TestEngine
	*testing.T

	c *fake.Clientset
	p *Provider

	mu            sync.Mutex
	steps         []string
	refuse        time.Time
	refuseReal    time.Time
	evictErr      error
	engineErr     error
	deleteErr     error
	nodeDeleteErr error
}

func newTerminateLab(t *testing.T, pods ...*ac.Pod) *terminateLab {
	l := &terminateLab{T: t}

	node := &ac.Node{ObjectMeta: am.ObjectMeta{Name: terminateNode}}
	node.Status.Conditions = []ac.NodeCondition{{Type: ac.NodeReady, Status: ac.ConditionTrue}}

	objs := []runtime.Object{node}
	for _, pod := range pods {
		objs = append(objs, pod)
	}

	l.c = fake.NewSimpleClientset(objs...)
	l.p = &Provider{Cluster: l.c, Engine: l, Namespace: terminateNamespace, ctx: context.Background()}

	l.c.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		create, ok := action.(k8stesting.CreateAction)
		if !ok || action.GetSubresource() != "eviction" {
			return false, nil, nil
		}
		ev, ok := create.GetObject().(*policyv1.Eviction)
		if !ok {
			return false, nil, nil
		}
		dryRun := ev.DeleteOptions != nil && len(ev.DeleteOptions.DryRun) > 0
		if time.Now().Before(l.refuse) || (!dryRun && time.Now().Before(l.refuseReal)) {
			return true, nil, ae.NewTooManyRequests("budget", 0)
		}
		if l.evictErr != nil {
			return true, nil, l.evictErr
		}
		if dryRun {
			l.step("ask " + ev.Namespace + "/" + ev.Name)
		} else {
			l.step("evict " + ev.Namespace + "/" + ev.Name)
		}
		return true, nil, nil
	})
	l.c.PrependReactor("delete", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
		if l.nodeDeleteErr != nil {
			return true, nil, l.nodeDeleteErr
		}
		l.step("delete node")
		return false, nil, nil
	})
	l.c.PrependReactor("delete", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if l.deleteErr != nil {
			return true, nil, l.deleteErr
		}
		if del, ok := action.(k8stesting.DeleteActionImpl); ok && len(del.DeleteOptions.DryRun) > 0 {
			l.step("ask force")
		} else {
			l.step("force")
		}
		return true, nil, nil
	})

	return l
}

func (l *terminateLab) TerminateNodeInstance(node *ac.Node) error {
	l.step("terminate " + node.Name)
	return l.engineErr
}

func (l *terminateLab) step(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.steps = append(l.steps, s)
}

func (l *terminateLab) ran() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.steps)
}

func (l *terminateLab) node() *ac.Node {
	node, err := l.c.CoreV1().Nodes().Get(context.TODO(), terminateNode, am.GetOptions{})
	if ae.IsNotFound(err) {
		return nil
	}
	require.NoError(l, err)
	return node
}

func (l *terminateLab) mark(owner string) *ac.Node {
	node := l.node()
	node.Annotations = map[string]string{AnnotationInstanceTerminate: owner}
	node.Spec.Unschedulable = true
	node, err := l.c.CoreV1().Nodes().Update(context.TODO(), node, am.UpdateOptions{})
	require.NoError(l, err)
	return node
}

func (l *terminateLab) requireReleased() {
	node := l.node()
	require.NotNil(l, node)
	require.True(l, node.Spec.Unschedulable)
	require.NotContains(l, node.Annotations, AnnotationInstanceTerminate)
}

func terminatePod(ns, name string) *ac.Pod {
	return &ac.Pod{
		ObjectMeta: am.ObjectMeta{Namespace: ns, Name: name},
		Spec:       ac.PodSpec{NodeName: terminateNode},
		Status:     ac.PodStatus{Phase: ac.PodRunning},
	}
}

func ownHost(t *testing.T) string {
	host, err := os.Hostname()
	require.NoError(t, err)
	return host
}

func TestInstanceTerminateAnswersBeforeSlowDrainEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTerminateLab(t, terminatePod("app", "web"))
		start := time.Now()
		l.refuse = start.Add(2 * time.Minute)

		require.NoError(t, l.p.InstanceTerminate(terminateNode))
		require.Equal(t, 45*time.Second, time.Since(start))

		node := l.node()
		require.True(t, node.Spec.Unschedulable)
		require.Equal(t, ownHost(t), node.Annotations[AnnotationInstanceTerminate])
		require.Empty(t, l.ran())

		time.Sleep(90 * time.Second)
		require.Nil(t, l.node())
		require.Equal(t, []string{"evict app/web", "terminate node1", "delete node"}, l.ran())
	})
}

func TestInstanceTerminateWaitsForQuickDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTerminateLab(t, terminatePod("app", "web"))
		start := time.Now()
		l.refuse = start.Add(30 * time.Second)

		require.NoError(t, l.p.InstanceTerminate(terminateNode))
		require.Equal(t, 30*time.Second, time.Since(start))
		require.Nil(t, l.node())
	})
}

func TestInstanceTerminateDrainFailure(t *testing.T) {
	for name, held := range map[string]time.Duration{"before the answer": 0, "after the answer": 6 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newTerminateLab(t, terminatePod("app", "web"))
				l.deleteErr = errors.New("api server gone")
				l.refuse = time.Now().Add(held)
				l.evictErr = errors.New("eviction broken")

				err := l.p.InstanceTerminate(terminateNode)
				if held == 0 {
					require.ErrorContains(t, err, "failed to drain node node1: failed to force-delete pod app/web: api server gone")
				} else {
					require.NoError(t, err)
					time.Sleep(held)
				}

				l.requireReleased()
				require.Empty(t, l.ran())
			})
		})
	}
}

func TestInstanceTerminateEngineFailureKeepsNode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := ownHost(t)
		l := newTerminateLab(t, terminatePod(terminateNamespace, host))
		l.engineErr = errors.New("not authorized")

		require.ErrorContains(t, l.p.InstanceTerminate(terminateNode), "not authorized")
		synctest.Wait()
		l.requireReleased()
		require.Equal(t, []string{"ask rack1-system/" + host, "terminate node1"}, l.ran())
	})
}

func TestInstanceTerminateNodeDeleteFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTerminateLab(t)
		l.nodeDeleteErr = errors.New("api server gone")

		require.ErrorContains(t, l.p.InstanceTerminate(terminateNode), "failed to delete node node1: api server gone")
		l.requireReleased()
	})
}

func TestInstanceTerminateFailureKeepsOtherMark(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTerminateLab(t, terminatePod("app", "web"))
		l.refuse = time.Now().Add(time.Minute)
		l.engineErr = errors.New("not authorized")

		require.NoError(t, l.p.InstanceTerminate(terminateNode))
		l.mark("api-other")
		time.Sleep(time.Minute)

		require.Equal(t, []string{"evict app/web", "terminate node1"}, l.ran())
		require.Equal(t, "api-other", l.node().Annotations[AnnotationInstanceTerminate])
	})
}

func TestInstanceTerminateEvictsOwnPodAfterAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := ownHost(t)
		l := newTerminateLab(t, terminatePod(terminateNamespace, host), terminatePod(terminateNamespace, "zz"))
		require.NoError(t, l.p.InstanceTerminate(terminateNode))
		synctest.Wait()

		own := terminateNamespace + "/" + host
		require.Equal(t, []string{"evict rack1-system/zz", "ask " + own, "terminate node1", "delete node", "evict " + own}, l.ran())
	})
}

func TestInstanceTerminateAnswersBeforeOwnEviction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := ownHost(t)
		l := newTerminateLab(t, terminatePod(terminateNamespace, host))
		start := time.Now()
		l.refuseReal = start.Add(10 * time.Second)

		require.NoError(t, l.p.InstanceTerminate(terminateNode))
		require.Zero(t, time.Since(start))

		time.Sleep(15 * time.Second)
		require.Equal(t, "evict rack1-system/"+host, l.ran()[len(l.ran())-1])
	})
}

func TestInstanceTerminateForcesOwnPodLast(t *testing.T) {
	for name, set := range map[string]func(*terminateLab, *ac.Node){
		"budget never allows": func(l *terminateLab, _ *ac.Node) { l.refuse = time.Now().Add(time.Hour) },
		"eviction broken":     func(l *terminateLab, _ *ac.Node) { l.evictErr = errors.New("eviction broken") },
		"node not ready":      func(_ *terminateLab, n *ac.Node) { n.Status.Conditions[0].Status = ac.ConditionUnknown },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newTerminateLab(t, terminatePod(terminateNamespace, ownHost(t)))
				node := l.node()
				set(l, node)
				_, err := l.c.CoreV1().Nodes().Update(context.TODO(), node, am.UpdateOptions{})
				require.NoError(t, err)

				require.NoError(t, l.p.InstanceTerminate(terminateNode))
				time.Sleep(11 * time.Minute)
				require.Equal(t, []string{"ask force", "terminate node1", "delete node", "force"}, l.ran())
			})
		})
	}
}

func TestInstanceTerminateWaitsForOwnBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTerminateLab(t, terminatePod(terminateNamespace, ownHost(t)))
		start := time.Now()
		l.refuse = start.Add(time.Minute)

		require.NoError(t, l.p.InstanceTerminate(terminateNode))
		require.Equal(t, 45*time.Second, time.Since(start))
		require.Empty(t, l.ran())

		time.Sleep(20 * time.Second)
		require.Nil(t, l.node())
	})
}

func TestInstanceTerminateOwnPodElsewhereStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pod := terminatePod(terminateNamespace, ownHost(t))
		pod.Spec.NodeName = "node2"
		l := newTerminateLab(t, pod)
		l.c.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, &ac.PodList{}, nil
		})

		require.NoError(t, l.p.InstanceTerminate(terminateNode))
		synctest.Wait()
		require.Equal(t, []string{"terminate node1", "delete node"}, l.ran())
	})
}

func TestInstanceTerminateLeavesReplacedPod(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pod := terminatePod("app", "db-0")
		pod.UID = "uid1"
		l := newTerminateLab(t, pod)
		l.evictErr = ae.NewConflict(schema.GroupResource{Resource: "pods"}, "db-0", errors.New("uid"))
		l.deleteErr = l.evictErr

		require.NoError(t, l.p.InstanceTerminate(terminateNode))

		var uids []types.UID
		for _, a := range l.c.Actions() {
			if del, ok := a.(k8stesting.DeleteActionImpl); ok && a.Matches("delete", "pods") {
				uids = append(uids, *del.DeleteOptions.Preconditions.UID)
			}
			if create, ok := a.(k8stesting.CreateAction); ok && a.GetSubresource() == "eviction" {
				ev, ok := create.GetObject().(*policyv1.Eviction)
				require.True(t, ok)
				uids = append(uids, *ev.DeleteOptions.Preconditions.UID)
			}
		}
		require.Equal(t, []types.UID{"uid1", "uid1"}, uids)
	})
}

func TestInstanceTerminatePanicIsAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTerminateLab(t)
		l.c.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
			panic("boom")
		})

		require.ErrorContains(t, l.p.InstanceTerminate(terminateNode), "boom")
		l.requireReleased()
	})
}

func TestInstanceTerminateRepeatJoinsRunningDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTerminateLab(t, terminatePod("app", "web"))
		start := time.Now()
		l.refuse = start.Add(70 * time.Second)

		require.NoError(t, l.p.InstanceTerminate(terminateNode))
		require.NoError(t, l.p.InstanceTerminate(terminateNode))
		require.Equal(t, 50*time.Second, time.Since(start))

		time.Sleep(25 * time.Second)
		require.Equal(t, []string{"evict app/web", "terminate node1", "delete node"}, l.ran())
	})
}

func TestInstanceTerminateMarkedNodeAnswersSooner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTerminateLab(t, terminatePod("app", "web"))
		l.mark("api-old")
		start := time.Now()
		l.refuse = start.Add(time.Minute)

		require.NoError(t, l.p.InstanceTerminate(terminateNode))
		require.Equal(t, 5*time.Second, time.Since(start))
		require.Equal(t, ownHost(t), l.node().Annotations[AnnotationInstanceTerminate])

		time.Sleep(time.Minute)
		require.Nil(t, l.node())
	})
}

func TestResumeInstanceTerminate(t *testing.T) {
	deleting := am.Now()

	tests := map[string]struct {
		owner   string
		pod     func(*ac.Pod)
		node    func(*ac.Node)
		getErr  error
		resumes bool
		cleared bool
	}{
		"owner gone":        {owner: "api-old", resumes: true},
		"owner terminating": {owner: "api-old", pod: func(p *ac.Pod) { p.DeletionTimestamp = &deleting }, resumes: true},
		"owner evicted":     {owner: "api-old", pod: func(p *ac.Pod) { p.Status.Phase = ac.PodFailed }, resumes: true},
		"owner alive":       {owner: "api-old", pod: func(*ac.Pod) {}},
		"own restart":       {owner: ownHost(t), pod: func(*ac.Pod) {}, resumes: true},
		"lookup fails":      {owner: "api-old", getErr: errors.New("timeout")},
		"stale event":       {owner: "api-old", node: func(n *ac.Node) { n.Annotations = nil }},
		"uncordoned":        {owner: "api-old", node: func(n *ac.Node) { n.Spec.Unschedulable = false }, cleared: true},
		"being deleted":     {owner: "api-old", node: func(n *ac.Node) { n.DeletionTimestamp = &deleting }},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newTerminateLab(t)
				node := l.mark(tt.owner)
				if tt.pod != nil {
					pod := terminatePod(terminateNamespace, tt.owner)
					pod.Spec.NodeName = "node2"
					tt.pod(pod)
					require.NoError(t, l.c.Tracker().Add(pod))
				}
				l.c.PrependReactor("get", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
					return tt.getErr != nil, nil, tt.getErr
				})
				if tt.node != nil {
					live := node.DeepCopy()
					tt.node(live)
					require.NoError(t, l.c.Tracker().Update(ac.SchemeGroupVersion.WithResource("nodes"), live, ""))
				}

				l.p.resumeInstanceTerminate(node)

				if tt.resumes {
					require.Nil(t, l.node())
					require.Contains(t, l.ran(), "terminate node1")
				} else {
					require.NotNil(t, l.node())
					require.Empty(t, l.ran())
				}
				if tt.cleared {
					require.NotContains(t, l.node().Annotations, AnnotationInstanceTerminate)
				}
			})
		})
	}
}

func TestNodeControllerResumesInstanceTerminate(t *testing.T) {
	for name, event := range map[string]func(*NodeController, *ac.Node) error{
		"add":    func(c *NodeController, n *ac.Node) error { return c.Add(n) },
		"update": func(c *NodeController, n *ac.Node) error { return c.Update(n, n) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := newTerminateLab(t)
				node := l.mark("api-old")
				node.CreationTimestamp = am.Now()

				require.NoError(t, event(&NodeController{provider: l.p, nodeMap: &sync.Map{}}, node))
				synctest.Wait()
				require.Nil(t, l.node())
			})
		})
	}
}

func TestNodeControllerInformerPerElection(t *testing.T) {
	c := &NodeController{provider: &Provider{Cluster: fake.NewSimpleClientset()}}
	require.NotSame(t, c.Informer(), c.Informer())
}
