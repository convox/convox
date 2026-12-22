package k8s_test

import (
	"errors"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	cvfake "github.com/convox/convox/provider/k8s/pkg/client/clientset/versioned/fake"
	tmock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes/fake"
)

type slowPodIdentityEngine struct {
	podIdentityTestEngine
	delay time.Duration
}

func (e *slowPodIdentityEngine) SyncPodIdentity(app string, m *manifest.Manifest) (time.Time, error) {
	time.Sleep(e.delay)
	return e.podIdentityTestEngine.SyncPodIdentity(app, m)
}

func TestReleasePromoteSlowLog(t *testing.T) {
	const slow = 300 * time.Millisecond

	tests := []struct {
		name  string
		limit time.Duration
		id    string
		err   error
		steps []string
	}{
		{name: "slow step", limit: slow, id: "release2", steps: []string{"validate", "templates", "pod_identity", "rds", "elasticache", "configs", "apply"}},
		{name: "fails in the slow step", limit: slow, id: "release2", err: errors.New("denied"), steps: []string{"validate", "templates", "pod_identity"}},
		{name: "no release", id: "", steps: []string{"validate", "apply"}},
		{name: "under the limit", limit: time.Minute, id: "release2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testProvider(t, func(p *k8s.Provider) {
				limit := *k8s.SlowPromoteForTest
				t.Cleanup(func() { *k8s.SlowPromoteForTest = limit })
				*k8s.SlowPromoteForTest = tt.limit

				p.Engine = &slowPodIdentityEngine{podIdentityTestEngine: podIdentityTestEngine{err: tt.err}, delay: slow}

				kk, _ := p.Cluster.(*fake.Clientset)
				cc, _ := p.Convox.(*cvfake.Clientset)
				aa, _ := p.Atom.(*atom.MockInterface)

				require.NoError(t, appCreate(kk, "rack1", "app1"))
				require.NoError(t, releaseCreateInline(cc, "rack1-app1", "release1", podIdentityTestManifest))
				require.NoError(t, releaseCreateInline(cc, "rack1-app1", "release2", podIdentityTestManifest))
				require.NoError(t, buildCreate(cc, "rack1-app1", "build1", "basic"))

				aa.On("Status", "rack1-app1", "app").Return("Running", "release1", nil)
				if tt.err == nil {
					aa.On("Apply", "rack1-app1", "app", tmock.Anything).Return(nil).Once()
				}

				stdout := captureStdout(t)
				err := p.ReleasePromote("app1", tt.id, structs.ReleasePromoteOptions{})
				out := stdout()

				if tt.err != nil {
					require.ErrorContains(t, err, tt.err.Error())
				} else {
					require.NoError(t, err)
				}

				lines := regexp.MustCompile(`(?m)^ns=release at=slow_promote app=app1 id=(\S*) elapsed=(\d+)((?: \w+=\d+)+)$`).FindAllStringSubmatch(out, -1)
				if tt.steps == nil {
					require.NotContains(t, out, "slow_promote")
					return
				}
				require.Len(t, lines, 1, out)
				require.Equal(t, tt.id, lines[0][1])

				names := []string{}
				took := map[string]int{}
				for _, m := range regexp.MustCompile(`(\w+)=(\d+)`).FindAllStringSubmatch(lines[0][3], -1) {
					names = append(names, m[1])
					took[m[1]], err = strconv.Atoi(m[2])
					require.NoError(t, err)
				}
				require.Equal(t, tt.steps, names)

				if tt.id != "" {
					elapsed, err := strconv.Atoi(lines[0][2])
					require.NoError(t, err)
					require.GreaterOrEqual(t, took["pod_identity"], int(slow.Milliseconds()))
					require.GreaterOrEqual(t, elapsed, took["pod_identity"])
				}
			})
		})
	}
}
