package atom

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	aa "github.com/convox/convox/pkg/atom/pkg/apis/atom/v1"
	afake "github.com/convox/convox/pkg/atom/pkg/client/clientset/versioned/fake"
	"github.com/stretchr/testify/require"
	ae "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	k8stesting "k8s.io/client-go/testing"
)

// rollout feeds every write to the controller in order, as the informer does.
type rollout struct {
	ac     *AtomController
	events watch.Interface
	prev   *aa.Atom
	t      *testing.T
}

func testRollout(t *testing.T, fn func(r *rollout)) {
	testController(func(ac *AtomController) {
		w, err := ac.convox.AtomV1().Atoms("ns1").Watch(context.Background(), am.ListOptions{})
		require.NoError(t, err)

		fn(&rollout{ac: ac, events: w, prev: &aa.Atom{}, t: t})
	})
}

func (r *rollout) promote(release string, deps ...string) {
	r.t.Helper()

	require.NoError(r.t, r.ac.atom.Apply("ns1", "app", &ApplyConfig{
		Dependencies: deps,
		Release:      release,
		Template:     []byte(fmt.Sprintf("kind: ConfigMap\nmetadata:\n  name: %s\n", release)),
		Timeout:      600,
	}))
}

func (r *rollout) live() *aa.Atom {
	r.t.Helper()

	a, err := r.ac.convox.AtomV1().Atoms("ns1").Get(context.Background(), "app", am.GetOptions{})
	require.NoError(r.t, err)

	return a.DeepCopy()
}

func (r *rollout) release(version string) string {
	r.t.Helper()

	if version == "" {
		return ""
	}

	v, err := r.ac.convox.AtomV1().AtomVersions("ns1").Get(context.Background(), version, am.GetOptions{})
	require.NoError(r.t, err)

	return v.Spec.Release
}

// until handles events up to and including the one that first shows state, or all of them when state is empty.
func (r *rollout) until(state string) []string {
	r.t.Helper()

	seen := []string{}

	for {
		select {
		case e := <-r.events.ResultChan():
			a, ok := e.Object.(*aa.Atom)
			require.True(r.t, ok)

			s := fmt.Sprintf("%s %s", r.release(a.Spec.CurrentVersion), a.Status)
			if n := len(seen); s != " " && (n == 0 || seen[n-1] != s) {
				seen = append(seen, s)
			}

			if e.Type == watch.Modified {
				_ = r.ac.Update(r.prev, a)
			}
			r.prev = a

			if s == state {
				return seen
			}
		default:
			require.Empty(r.t, state, "state was never reached, saw %v", seen)
			return seen
		}
	}
}

func failReleases(releases ...string) func(int, []byte, ...string) ([]byte, error) {
	return func(_ int, data []byte, _ ...string) ([]byte, error) {
		for _, release := range releases {
			if bytes.Contains(data, []byte("name: "+release+"\n")) {
				return []byte("error"), fmt.Errorf("exit status 1")
			}
		}
		return nil, nil
	}
}

func TestRollout(t *testing.T) {
	tests := []struct {
		Name   string
		Fail   []string
		Expect []string
	}{
		{Name: "success", Expect: []string{"R2 Pending", "R2 Updating", "R2 Running"}},
		{Name: "failed apply", Fail: []string{"R2"}, Expect: []string{"R2 Pending", "R2 Error", "R1 Error", "R1 Rollback", "R1 Reverted"}},
		{Name: "failed rollback", Fail: []string{"R1", "R2"}, Expect: []string{"R2 Pending", "R2 Error", "R1 Error", "R1 Failure"}},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			testRollout(t, func(r *rollout) {
				stubKubectl(t, nil, nil)
				r.promote("R1")
				require.Equal(t, []string{"R1 Pending", "R1 Updating", "R1 Running"}, r.until(""))

				stubKubectl(t, nil, failReleases(test.Fail...))
				r.promote("R2")
				require.Equal(t, test.Expect, r.until(""))
			})
		})
	}
}

func TestPromoteBeforePreviousVersionReportsRunning(t *testing.T) {
	stubKubectl(t, nil, nil)

	testRollout(t, func(r *rollout) {
		r.promote("R1")
		r.until("R1 Pending")
		r.promote("R2", "dep1")
		require.Equal(t, []string{"R1 Pending", "R1 Updating", "R2 Pending"}, r.until(""))
		require.Equal(t, []string{"dep1"}, r.live().Spec.Dependencies)

		a := r.live()
		a.Spec.Dependencies = nil
		_, err := r.ac.convox.AtomV1().Atoms("ns1").Update(context.Background(), a, am.UpdateOptions{})
		require.NoError(t, err)
		require.Equal(t, []string{"R2 Pending", "R2 Updating", "R2 Running"}, r.until(""))
	})
}

func TestPromoteDuringApply(t *testing.T) {
	tests := []struct {
		Name   string
		During string
		Fail   []string
	}{
		{Name: "promote", During: "R2"},
		{Name: "rollback", During: "R1", Fail: []string{"R2"}},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			testRollout(t, func(r *rollout) {
				stubKubectl(t, nil, nil)
				r.promote("R1")
				r.until("")

				fail := failReleases(test.Fail...)
				stubKubectl(t, nil, func(call int, data []byte, args ...string) ([]byte, error) {
					if bytes.Contains(data, []byte("name: "+test.During+"\n")) {
						r.promote("R3", "dep1")
					}
					return fail(call, data, args...)
				})

				r.promote("R2")
				r.until("")

				a := r.live()
				require.Equal(t, "R3 Pending", fmt.Sprintf("%s %s", r.release(a.Spec.CurrentVersion), a.Status))
				require.Equal(t, []string{"dep1"}, a.Spec.Dependencies)
			})
		})
	}
}

func TestPromoteAfterCancel(t *testing.T) {
	testRollout(t, func(r *rollout) {
		stubKubectl(t, nil, nil)
		r.promote("R1")
		r.until("")

		r.promote("R2")
		r.until("R2 Pending")
		require.NoError(t, r.ac.atom.Cancel("ns1", "app"))

		stubKubectl(t, nil, failReleases("R3"))
		r.promote("R3")
		require.Equal(t, []string{"R2 Pending", "R2 Updating", "R2 Cancelled", "R3 Pending", "R3 Error", "R1 Error", "R1 Rollback", "R1 Reverted"}, r.until(""))
	})
}

func TestCancelDuringApply(t *testing.T) {
	testRollout(t, func(r *rollout) {
		stubKubectl(t, nil, nil)
		r.promote("R1")
		r.until("")
		good := r.live().Spec.CurrentVersion

		r.promote("R2")
		stubKubectl(t, nil, func(_ int, _ []byte, _ ...string) ([]byte, error) {
			return nil, r.ac.atom.Cancel("ns1", "app")
		})
		r.until("R2 Pending")
		require.Equal(t, aa.AtomStatus("Cancelled"), r.live().Status)

		stubKubectl(t, nil, nil)
		r.promote("R3")
		require.Equal(t, good, r.live().Spec.PreviousVersion)
		require.Equal(t, []string{"R2 Pending", "R2 Cancelled", "R3 Pending", "R3 Updating", "R3 Running"}, r.until(""))
	})
}

func TestRollbackSwapConflict(t *testing.T) {
	testRollout(t, func(r *rollout) {
		stubKubectl(t, nil, nil)
		r.promote("R1")
		r.until("")

		r.promote("R2")
		require.NoError(t, r.ac.atom.Cancel("ns1", "app"))
		cancelled := r.live()

		fa, ok := r.ac.convox.(*afake.Clientset)
		require.True(t, ok)
		conflicts := 0
		fa.PrependReactor("update", "atoms", func(_ k8stesting.Action) (bool, runtime.Object, error) {
			conflicts++
			return conflicts == 1, nil, ae.NewConflict(schema.GroupResource{Resource: "atoms"}, "app", nil)
		})

		require.Error(t, r.ac.Update(&aa.Atom{}, cancelled))
		require.Equal(t, cancelled.Spec.CurrentVersion, r.live().Spec.CurrentVersion)
		require.Equal(t, aa.AtomStatus("Failure"), r.live().Status)
	})
}

func TestApplyTemplatePrunesAfterForce(t *testing.T) {
	for _, prune := range []error{nil, fmt.Errorf("exit status 1")} {
		t.Run(fmt.Sprintf("prune error %v", prune), func(t *testing.T) {
			calls := stubKubectl(t, []string{"apps/v1/Deployment"}, func(call int, _ []byte, _ ...string) ([]byte, error) {
				switch call {
				case 0:
					return []byte("field is immutable"), fmt.Errorf("exit status 1")
				case 1:
					return []byte("applied"), nil
				default:
					return []byte("error"), prune
				}
			})

			testClient(t, func(c *Client) {
				_, err := c.applyTemplate("ns1", []byte(testDeploymentDocument), "atom=abc")
				require.NoError(t, err)
			})

			require.Len(t, *calls, 3)
			require.Equal(t, []string{"--force"}, (*calls)[1].args)
			require.Equal(t, (*calls)[0], (*calls)[2])
		})
	}
}

func TestCancelDuringRollback(t *testing.T) {
	testRollout(t, func(r *rollout) {
		stubKubectl(t, nil, nil)
		r.promote("R1")
		r.until("")
		good := r.live().Spec.CurrentVersion

		r.promote("R2")
		require.NoError(t, r.ac.atom.Cancel("ns1", "app"))
		stubKubectl(t, nil, func(_ int, _ []byte, _ ...string) ([]byte, error) {
			require.EqualError(t, r.ac.atom.Cancel("ns1", "app"), "not currently updating")
			return nil, nil
		})
		r.until("")

		require.Equal(t, good, r.live().Spec.CurrentVersion)
		require.Equal(t, aa.AtomStatus("Reverted"), r.live().Status)
	})
}

func TestUpdateSuperseded(t *testing.T) {
	newer := map[string]func(r *rollout){
		"version": func(r *rollout) { r.promote("R3", "dep1") },
		"status":  func(r *rollout) { require.NoError(r.t, r.ac.atom.Cancel("ns1", "app")) },
	}

	for _, status := range []string{"Pending", "Updating", "Rollback", "Cancelled", "Deadline", "Error"} {
		for name, change := range newer {
			if name == "status" && status == "Cancelled" {
				continue
			}

			t.Run(fmt.Sprintf("%s with a newer %s", status, name), func(t *testing.T) {
				calls := stubKubectl(t, nil, nil)

				testRollout(t, func(r *rollout) {
					r.promote("R1")
					r.promote("R2")

					stale := r.live()
					stale.Status = aa.AtomStatus(status)

					change(r)
					live := r.live()

					require.NoError(t, r.ac.Update(&aa.Atom{}, stale))
					require.Equal(t, live, r.live())
					require.Empty(t, *calls)
				})
			})
		}
	}
}

func TestApplyKeepsRollbackTarget(t *testing.T) {
	tests := []struct {
		Status   string
		Previous string
		Expect   string
	}{
		{Status: "Pending", Previous: "v1", Expect: "v1"},
		{Status: "Cancelled", Previous: "v1", Expect: "v1"},
		{Status: "Deadline", Previous: "v1", Expect: "v1"},
		{Status: "Error", Previous: "v1", Expect: "v1"},
		{Status: "Cancelled", Expect: "v2"},
		{Status: "Deadline", Expect: "v2"},
		{Status: "Error", Expect: "v2"},
		{Status: "Updating", Previous: "v1", Expect: "v2"},
		{Status: "Running", Previous: "v1", Expect: "v2"},
		{Status: "Rollback", Expect: "v2"},
		{Status: "Reverted", Expect: "v2"},
		{Status: "Failure", Previous: "v1", Expect: "v2"},
	}

	for _, test := range tests {
		t.Run(fmt.Sprintf("%s previous=%q", test.Status, test.Previous), func(t *testing.T) {
			testRollout(t, func(r *rollout) {
				spec := aa.AtomSpec{CurrentVersion: "v2", PreviousVersion: test.Previous}
				require.NoError(t, atomCreate(r.ac.convox, "ns1", "app", test.Status, "v2", spec))

				r.promote("R3")
				require.Equal(t, test.Expect, r.live().Spec.PreviousVersion)
			})
		})
	}
}
