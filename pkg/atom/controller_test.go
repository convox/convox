package atom

import (
	"context"
	"testing"
	"time"

	aa "github.com/convox/convox/pkg/atom/pkg/apis/atom/v1"
	afake "github.com/convox/convox/pkg/atom/pkg/client/clientset/versioned/fake"
	"github.com/convox/convox/pkg/kctl"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func TestClient(t *testing.T) {
	testController(func(ac *AtomController) {
		assert.NotNil(t, ac.Client())
	})
}

func TestStart(t *testing.T) {
	testController(func(ac *AtomController) {
		assert.Nil(t, ac.Start())
	})
}

func TestStop(t *testing.T) {
	testController(func(ac *AtomController) {
		assert.Nil(t, ac.Stop())
	})
}

func TestAdd(t *testing.T) {
	testController(func(ac *AtomController) {
		assert.Nil(t, ac.Add(5))
	})
}

func TestAddCancelled(t *testing.T) {
	tests := []struct {
		Name     string
		Status   string
		Previous string
		Deadline int32
		Age      time.Duration
		Expect   string
	}{
		{Name: "missed cancel", Status: "Cancelled", Previous: "v1", Deadline: 30, Age: 10 * time.Minute, Expect: "Rollback"},
		{Name: "missed cancel of a long rollout", Status: "Cancelled", Previous: "v1", Deadline: 3000, Age: 50 * time.Minute, Expect: "Rollback"},
		{Name: "old cancel", Status: "Cancelled", Previous: "v1", Deadline: 3000, Age: 66 * time.Minute, Expect: "Cancelled"},
		{Name: "no previous version", Status: "Cancelled", Expect: "Cancelled"},
		{Name: "error", Status: "Error", Previous: "v1", Expect: "Error"},
		{Name: "running", Status: "Running", Previous: "v1", Expect: "Running"},
		{Name: "updating", Status: "Updating", Previous: "v1", Expect: "Updating"},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			calls := stubKubectl(t, nil, nil)

			testController(func(ac *AtomController) {
				spec := aa.AtomSpec{CurrentVersion: "v2", PreviousVersion: test.Previous, ProgressDeadlineSeconds: test.Deadline}
				require.NoError(t, atomCreate(ac.convox, "ns1", "app", test.Status, "v1", spec))

				a, err := ac.convox.AtomV1().Atoms("ns1").Get(context.Background(), "app", am.GetOptions{})
				require.NoError(t, err)
				a.Started = am.NewTime(time.Now().Add(-test.Age))

				require.NoError(t, ac.Add(a))

				got, err := ac.convox.AtomV1().Atoms("ns1").Get(context.Background(), "app", am.GetOptions{})
				require.NoError(t, err)
				require.Equal(t, aa.AtomStatus(test.Expect), got.Status)

				if test.Expect == "Rollback" {
					require.Equal(t, "v1", got.Spec.CurrentVersion)
					require.NotEmpty(t, *calls)
				} else {
					require.Equal(t, "v2", got.Spec.CurrentVersion)
					require.Empty(t, *calls)
				}
			})
		})
	}
}

func TestDelete(t *testing.T) {
	testController(func(ac *AtomController) {
		assert.Nil(t, ac.Delete(5))
	})
}

func TestUpdate(t *testing.T) {
	tests := []struct {
		Name          string
		AtomNamespace string
		AtomName      string
		AtomStatus    string
		AtomVersion   string
		AtomSpec      aa.AtomSpec
		Prev          interface{}
		Curr          *aa.Atom
		Err           error
	}{
		{
			Name:          "Success",
			AtomNamespace: "ns1",
			AtomName:      "atom1",
			AtomStatus:    "Updating",
			AtomVersion:   "v1",
			AtomSpec:      aa.AtomSpec{},
			Prev:          &aa.Atom{},
			Curr:          &aa.Atom{},
			Err:           nil,
		},
		{
			Name:          "Success - Different Status - Failure",
			AtomNamespace: "ns2",
			AtomName:      "atom2",
			AtomStatus:    "Failure",
			AtomVersion:   "v2",
			Prev: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom2",
				},
				Status: aa.AtomStatus("Pending"),
			},
			Curr: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom2",
				},
				Status: aa.AtomStatus("Failure"),
			},
			Err: nil,
		},
		{
			Name:          "Success - Different Status - Success",
			AtomNamespace: "ns3",
			AtomName:      "atom3",
			AtomStatus:    "Success",
			AtomVersion:   "v3",
			Prev: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom3",
				},
				Status: aa.AtomStatus("Pending"),
			},
			Curr: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom3",
				},
				Status: aa.AtomStatus("Success"),
			},
			Err: nil,
		},
		{
			Name:          "Different Status - Rollback - Reverted",
			AtomNamespace: "atom.controller",
			AtomName:      "atom4",
			AtomStatus:    "Reverted",
			AtomVersion:   "v4",
			Prev: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom4",
				},
				Status: aa.AtomStatus("Running"),
			},
			Curr: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom4",
				},
				Status: aa.AtomStatus("Rollback"),
			},
			Err: nil,
		},
		{
			Name:          "Updating - Running",
			AtomNamespace: "atom.controller",
			AtomName:      "atom6",
			AtomStatus:    "Running",
			AtomVersion:   "v6",
			Prev: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom6",
				},
				Status: aa.AtomStatus("Updating"),
			},
			Curr: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom6",
				},
				Status: aa.AtomStatus("Updating"),
			},
			Err: nil,
		},
		{
			Name:          "Cancelled - Failure",
			AtomNamespace: "atom.controller",
			AtomName:      "atom8",
			AtomStatus:    "Failure",
			AtomVersion:   "v8",
			Prev: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom8",
				},
				Status: aa.AtomStatus("Cancelled"),
			},
			Curr: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom8",
				},
				Status: aa.AtomStatus("Cancelled"),
			},
			Err: nil,
		},
		{
			Name:          "Pending - Error",
			AtomNamespace: "atom.controller",
			AtomName:      "atom9",
			AtomStatus:    "Rollback",
			AtomVersion:   "v9",
			Prev: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom9",
				},
				Status: aa.AtomStatus("Pending"),
			},
			Curr: &aa.Atom{
				ObjectMeta: am.ObjectMeta{
					Name: "atom9",
				},
				Status: aa.AtomStatus("Error"),
			},
			Err: nil,
		},
		{
			Name:          "Wrong atom assert",
			AtomNamespace: "nserr1",
			AtomName:      "atomerr1",
			AtomStatus:    "Updating",
			Prev:          afake.NewSimpleClientset(),
			Curr:          &aa.Atom{},
			Err:           errors.New("could not assert atom for type: *fake.Clientset"),
		},
	}

	testController(func(ac *AtomController) {
		for _, test := range tests {
			fn := func(t *testing.T) {
				require.NoError(t, atomCreate(
					ac.convox,
					test.AtomNamespace,
					test.AtomName,
					test.AtomStatus,
					test.AtomVersion,
					test.AtomSpec,
				))

				test.Curr.Namespace = test.AtomNamespace

				err := ac.Update(test.Prev, test.Curr)
				if test.Err == nil {
					require.NoError(t, err)

					a, err := ac.convox.AtomV1().Atoms(test.AtomNamespace).Get(context.Background(), test.AtomName, am.GetOptions{})
					require.NoError(t, err)
					require.Equal(t, aa.AtomStatus(test.AtomStatus), a.Status)
				} else {
					assert.Equal(t, test.Err.Error(), err.Error())
				}
			}

			t.Run(test.Name, fn)
		}
	})
}

func testController(fn func(*AtomController)) {
	fa := afake.NewSimpleClientset()
	fakeK8s := fake.NewSimpleClientset()

	client := &Client{
		Atom:   fa,
		config: &rest.Config{},
		k8s:    fakeK8s,
	}

	fac := client.Atom.(*afake.Clientset)

	a := &AtomController{
		atom:       client,
		convox:     fac,
		kubernetes: fakeK8s,
	}

	c, _ := kctl.NewController("kube-system", "convox-atom", a)

	a.controller = c

	fn(a)
}
