package k8s_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	cvfake "github.com/convox/convox/provider/k8s/pkg/client/clientset/versioned/fake"
	tmock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	ktest "k8s.io/client-go/testing"
)

func promoteStatusApp(t *testing.T, p *k8s.Provider, app string, anno map[string]string) *fake.Clientset {
	t.Helper()

	kk, ok := p.Cluster.(*fake.Clientset)
	require.True(t, ok)
	cc, ok := p.Convox.(*cvfake.Clientset)
	require.True(t, ok)

	require.NoError(t, appCreateWithAnnotation(kk, "rack1", app, anno))
	require.NoError(t, buildCreate(cc, "rack1-"+app, "build1", "basic"))
	for _, id := range []string{"release1", "release2"} {
		require.NoError(t, releaseCreateInline(cc, "rack1-"+app, id, podIdentityTestManifest))
	}

	// the fake clientset ignores a resourceVersion in a patch, the API server does not
	kk.PrependReactor("patch", "namespaces", func(action ktest.Action) (bool, runtime.Object, error) {
		pa, ok := action.(ktest.PatchAction)
		if !ok || pa.GetPatchType() != types.MergePatchType {
			return false, nil, nil
		}
		var patch ac.Namespace
		if err := json.Unmarshal(pa.GetPatch(), &patch); err != nil {
			return true, nil, err
		}
		cur, err := kk.Tracker().Get(pa.GetResource(), "", pa.GetName())
		if err != nil {
			return true, nil, err
		}
		if ns, ok := cur.(*ac.Namespace); ok && patch.ResourceVersion != "" && patch.ResourceVersion != ns.ResourceVersion {
			return true, nil, kerr.NewConflict(pa.GetResource().GroupResource(), pa.GetName(), errors.New("modified"))
		}
		return false, nil, nil
	})

	promoteStatusSet(t, kk, app, "1", nil)

	// lets the watcher a promote starts finish
	t.Cleanup(func() {
		promoteStatusSet(t, kk, app, "9", map[string]string{"convox.com/app-status": "Running", "convox.com/app-release": "release2"})
	})

	return kk
}

func promoteStatusSet(t *testing.T, kk *fake.Clientset, app, version string, anno map[string]string) {
	t.Helper()
	ns := promoteStatusNamespace(t, kk, app)
	ns.ResourceVersion = version
	for k, v := range anno {
		ns.Annotations[k] = v
	}
	_, err := kk.CoreV1().Namespaces().Update(context.Background(), ns, am.UpdateOptions{})
	require.NoError(t, err)
}

func promoteStatusNamespace(t *testing.T, kk *fake.Clientset, app string) *ac.Namespace {
	t.Helper()
	ns, err := kk.CoreV1().Namespaces().Get(context.Background(), "rack1-"+app, am.GetOptions{})
	require.NoError(t, err)
	return ns
}

func promoteStatusRunning() map[string]string {
	return map[string]string{
		"convox.com/app-status":           "Running",
		"convox.com/app-release":          "release1",
		"convox.com/app-atom-cur-version": "v1",
	}
}

func TestReleasePromote_AppReadsUpdatingWithoutController(t *testing.T) {
	testProvider(t, func(p *k8s.Provider) {
		kk := promoteStatusApp(t, p, "pstatus1", promoteStatusRunning())
		aa, ok := p.Atom.(*atom.MockInterface)
		require.True(t, ok)

		var applied []string
		aa.On("Status", "rack1-pstatus1", "app").Return("Pending", "release2", nil)
		aa.On("Apply", "rack1-pstatus1", "app", tmock.Anything).Return(nil).Run(func(args tmock.Arguments) {
			cfg, ok := args.Get(2).(*atom.ApplyConfig)
			require.True(t, ok)
			applied = append(applied, cfg.Release)
		})

		require.NoError(t, p.ReleasePromote("pstatus1", "release2", structs.ReleasePromoteOptions{}))

		a, err := p.AppGet("pstatus1")
		require.NoError(t, err)
		require.Equal(t, "updating", a.Status)
		require.Equal(t, "release2", a.Release)
		require.Equal(t, "v1", promoteStatusNamespace(t, kk, "pstatus1").Annotations["convox.com/app-atom-cur-version"])

		k8s.ScanReleasePromoteAnnotationsForTest(p, context.Background())
		require.Contains(t, promoteStatusNamespace(t, kk, "pstatus1").Annotations, structs.ReleasePromoteWatchAnnotation)

		require.NoError(t, p.AppUpdate("pstatus1", structs.AppUpdateOptions{Lock: options.Bool(false)}))
		require.Equal(t, []string{"release2", "release2"}, applied)
	})
}

func TestReleasePromote_LeavesNewerStatusAlone(t *testing.T) {
	testProvider(t, func(p *k8s.Provider) {
		kk := promoteStatusApp(t, p, "pstatus2", promoteStatusRunning())
		aa, ok := p.Atom.(*atom.MockInterface)
		require.True(t, ok)

		aa.On("Status", "rack1-pstatus2", "app").Return("Running", "release2", nil)
		aa.On("Apply", "rack1-pstatus2", "app", tmock.Anything).Return(nil).Run(func(tmock.Arguments) {
			promoteStatusSet(t, kk, "pstatus2", "2", map[string]string{
				"convox.com/app-status":           "Running",
				"convox.com/app-release":          "release2",
				"convox.com/app-atom-cur-version": "v2",
			})
		})

		require.NoError(t, p.ReleasePromote("pstatus2", "release2", structs.ReleasePromoteOptions{}))
		require.Equal(t, "Running", promoteStatusNamespace(t, kk, "pstatus2").Annotations["convox.com/app-status"])
	})
}

func TestReleasePromote_StatusNotWritten(t *testing.T) {
	for _, c := range []struct {
		name     string
		app      string
		id       string
		anno     map[string]string
		applyErr error
		patchErr error
		status   string
	}{
		{name: "apply fails", app: "pstatus3", id: "release2", anno: promoteStatusRunning(), applyErr: errors.New("apply failed"), status: "running"},
		{name: "patch fails", app: "pstatus4", id: "release2", anno: promoteStatusRunning(), patchErr: errors.New("patch failed"), status: "running"},
		{name: "same release", app: "pstatus6", id: "release1", anno: promoteStatusRunning(), status: "running"},
		{name: "no release yet", app: "pstatus5", id: "release2", anno: map[string]string{}, status: "rollback"},
	} {
		t.Run(c.name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				kk := promoteStatusApp(t, p, c.app, c.anno)
				aa, ok := p.Atom.(*atom.MockInterface)
				require.True(t, ok)
				aa.On("Status", "rack1-"+c.app, "app").Return("Rollback", "", nil).Maybe()
				aa.On("Apply", "rack1-"+c.app, "app", tmock.Anything).Return(c.applyErr)
				if c.patchErr != nil {
					kk.PrependReactor("patch", "namespaces", func(ktest.Action) (bool, runtime.Object, error) {
						return true, nil, c.patchErr
					})
				}

				err := p.ReleasePromote(c.app, c.id, structs.ReleasePromoteOptions{})
				if c.applyErr != nil {
					require.ErrorContains(t, err, c.applyErr.Error())
				} else {
					require.NoError(t, err)
				}

				ns := promoteStatusNamespace(t, kk, c.app)
				require.Equal(t, c.anno["convox.com/app-status"], ns.Annotations["convox.com/app-status"])
				require.Equal(t, c.anno["convox.com/app-release"], ns.Annotations["convox.com/app-release"])

				a, err := p.AppGet(c.app)
				require.NoError(t, err)
				require.Equal(t, c.status, a.Status)
			})
		})
	}
}
