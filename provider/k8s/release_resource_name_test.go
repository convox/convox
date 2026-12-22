package k8s_test

import (
	"errors"
	"testing"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	cvfake "github.com/convox/convox/provider/k8s/pkg/client/clientset/versioned/fake"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes/fake"
)

func resourceNamesManifest(kind string, names []string) string {
	m := "services:\n  web:\n    image: docker.io/library/nginx\n    port: 5000\n"
	if len(names) > 0 {
		m += "resources:\n"
	}
	for _, n := range names {
		m += "  " + n + ":\n    type: " + kind + "\n"
	}
	return m
}

func TestReleasePromoteResourceNames(t *testing.T) {
	tests := []struct {
		name      string
		kind      string
		running   []string
		next      []string
		newApp    bool
		repromote bool
		force     bool
		conflict  string
	}{
		{name: "AddsSecondName", running: []string{"pg14"}, next: []string{"pg14", "pg16"}, conflict: "resources pg14 and pg16 "},
		{name: "AddsSecondNameFirst", running: []string{"pg14"}, next: []string{"pg16", "pg14"}, conflict: "resources pg16 and pg14 "},
		// the test provider has no RDS client, so this one panics if the check runs after provisioning
		{name: "AddsSecondNameRds", kind: "rds-postgres", running: []string{"pg14"}, next: []string{"pg14", "pg16"}, conflict: "resources pg14 and pg16 "},
		{name: "NewApp", next: []string{"db1", "db2"}, newApp: true, conflict: "resources db1 and db2 "},
		{name: "ThirdNameJoinsRunningPair", running: []string{"db1", "db2"}, next: []string{"db1", "db2", "db3"}, conflict: "resources db1 and db3 "},
		{name: "ReplacesOneOfRunningPair", running: []string{"db1", "db2"}, next: []string{"db2", "db3"}, conflict: "resources db2 and db3 "},
		{name: "RunningPair", running: []string{"db1", "db2"}, next: []string{"db2", "db1"}},
		{name: "Repromote", next: []string{"db1", "db2"}, repromote: true},
		{name: "Force", running: []string{"pg14"}, next: []string{"pg14", "pg16"}, force: true},
		{name: "DifferentLetters", running: []string{"pg14"}, next: []string{"pg14", "pgnew"}},
		{name: "NewAppSingleName", next: []string{"db1"}, newApp: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind := tt.kind
			if kind == "" {
				kind = "redis"
			}

			testProvider(t, func(p *k8s.Provider) {
				kk, ok := p.Cluster.(*fake.Clientset)
				require.True(t, ok)
				require.NoError(t, appCreate(kk, "rack1", "app1"))

				cc, ok := p.Convox.(*cvfake.Clientset)
				require.True(t, ok)
				require.NoError(t, releaseCreateInline(cc, "rack1-app1", "release0", resourceNamesManifest(kind, tt.running)))
				require.NoError(t, releaseCreateInline(cc, "rack1-app1", "release1", resourceNamesManifest(kind, tt.next)))
				require.NoError(t, buildCreate(cc, "rack1-app1", "build1", "basic"))

				current := "release0"
				switch {
				case tt.newApp:
					current = ""
				case tt.repromote:
					current = "release1"
				}

				aa, ok := p.Atom.(*atom.MockInterface)
				require.True(t, ok)
				aa.On("Status", "rack1-app1", "app").Return("Running", current, nil)

				applied := false
				aa.On("Apply", "rack1-app1", "app", mock.Anything).Return(nil).Maybe().Run(func(mock.Arguments) {
					applied = true
				})

				err := p.ReleasePromote("app1", "release1", structs.ReleasePromoteOptions{Force: options.Bool(tt.force)})

				if tt.conflict == "" {
					require.NoError(t, err)
					require.True(t, applied)
					return
				}

				require.ErrorContains(t, err, tt.conflict)
				require.ErrorContains(t, err, "give the new one a name that differs in letters")
				require.ErrorContains(t, err, `use "convox releases rollback <release> --force"`)
				var he *structs.HttpError
				require.True(t, errors.As(err, &he))
				require.Equal(t, 400, he.Code())
				require.False(t, applied)
			})
		})
	}
}
