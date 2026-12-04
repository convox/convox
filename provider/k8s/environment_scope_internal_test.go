package k8s

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/manifest"
	cxmock "github.com/convox/convox/pkg/mock"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	ca "github.com/convox/convox/provider/k8s/pkg/apis/convox/v1"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

type envScopeEngine struct {
	*cxmock.TestEngine
}

func (envScopeEngine) AppParameters() map[string]string {
	return map[string]string{"BuildCpu": "", structs.AppParamEnvironmentScope: ""}
}

func TestEnvironmentScope(t *testing.T) {
	e := structs.Environment{"A": "1", "B": "2", "C": "3"}

	base := map[string]string{
		"APP":     "app1",
		"PORT":    "5000",
		"RACK":    "rack1",
		"RELEASE": "R1",
		"SERVICE": "web",
	}

	tests := []struct {
		name     string
		scope    string
		declared []string
		want     map[string]string
	}{
		{name: "unset", declared: []string{"A"}, want: map[string]string{"A": "1", "B": "2", "C": "3"}},
		{name: "app", scope: "app", declared: []string{"A"}, want: map[string]string{"A": "1", "B": "2", "C": "3"}},
		{name: "service", scope: "service", declared: []string{"A", "B=dflt"}, want: map[string]string{"A": "1", "B": "2"}},
		{name: "service default", scope: "service", declared: []string{"A", "D=dflt"}, want: map[string]string{"A": "1", "D": "dflt"}},
		{name: "service wildcard", scope: "service", declared: []string{"*"}, want: map[string]string{"A": "1", "B": "2", "C": "3"}},
		{name: "service nothing declared", scope: "service", want: map[string]string{}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := &Provider{Name: "rack1", AppRackURLDisable: true}

			a := &structs.App{Name: "app1", Parameters: map[string]string{}}
			if tc.scope != "" {
				a.Parameters[structs.AppParamEnvironmentScope] = tc.scope
			}

			s := manifest.Service{Name: "web", Environment: tc.declared, Port: manifest.ServicePortScheme{Port: 5000}}

			env, err := p.environment(a, &structs.Release{Id: "R1"}, s, e)
			require.NoError(t, err)

			want := map[string]string{}
			for k, v := range base {
				want[k] = v
			}
			for k, v := range tc.want {
				want[k] = v
			}

			require.Equal(t, want, env)
		})
	}
}

func envScopeProvider(t *testing.T, params string) (*Provider, *atom.MockInterface) {
	t.Helper()

	p, a := staleReadProvider(t, appNamespaceObject(params, false), appNamespaceObject(params, false))
	p.Engine = envScopeEngine{&cxmock.TestEngine{}}

	return p, a
}

func TestEnvironmentScopeRefusesUnknownValues(t *testing.T) {
	for _, v := range []string{"foo", "Service", "APP"} {
		t.Run(v, func(t *testing.T) {
			p, _ := envScopeProvider(t, `{"BuildCpu":"256"}`)

			err := p.AppUpdate("app1", structs.AppUpdateOptions{Parameters: map[string]string{
				"BuildCpu":                       "512",
				structs.AppParamEnvironmentScope: v,
			}})

			var he *structs.HttpError
			require.True(t, errors.As(err, &he))
			require.Equal(t, 400, he.Code())
			require.EqualError(t, he, fmt.Sprintf("invalid EnvironmentScope: %s (allowed: app, service)", v))
			require.Equal(t, `{"BuildCpu":"256"}`, liveParams(t, p))
		})
	}
}

func TestEnvironmentScopeAcceptsValues(t *testing.T) {
	for _, v := range []string{"", "app", "service"} {
		t.Run(v, func(t *testing.T) {
			p, a := envScopeProvider(t, `{}`)
			a.On("Apply", "rack1-app1", "app", mock.Anything).Return(nil)

			require.NoError(t, p.AppUpdate("app1", structs.AppUpdateOptions{Parameters: map[string]string{structs.AppParamEnvironmentScope: v}}))
			require.Equal(t, fmt.Sprintf(`{"EnvironmentScope":%q}`, v), liveParams(t, p))
		})
	}
}

func TestEnvironmentScopeSetUsesFullPromoteDeadline(t *testing.T) {
	full := int32(manifest.DefaultProgressDeadlineSeconds)

	tests := []struct {
		name   string
		stored string
		set    map[string]string
		want   int32
	}{
		{name: "enable", stored: `{}`, set: map[string]string{structs.AppParamEnvironmentScope: "service"}, want: full},
		{name: "disable", stored: `{"EnvironmentScope":"service"}`, set: map[string]string{structs.AppParamEnvironmentScope: "app"}, want: full},
		{name: "clear", stored: `{"EnvironmentScope":"service"}`, set: map[string]string{structs.AppParamEnvironmentScope: ""}, want: full},
		{name: "unset to app", stored: `{}`, set: map[string]string{structs.AppParamEnvironmentScope: "app"}, want: full},
		{name: "unchanged", stored: `{"EnvironmentScope":"service"}`, set: map[string]string{structs.AppParamEnvironmentScope: "service"}, want: full},
		{name: "other parameter", stored: `{"EnvironmentScope":"service"}`, set: map[string]string{"BuildCpu": "256"}, want: 30},
		{name: "lock only", stored: `{"EnvironmentScope":"service"}`, want: 30},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, a := envScopeProvider(t, tc.stored)

			var timeout int32
			a.On("Apply", "rack1-app1", "app", mock.Anything).Return(nil).Run(func(args mock.Arguments) {
				cfg, ok := args.Get(2).(*atom.ApplyConfig)
				require.True(t, ok)
				timeout = cfg.Timeout
			})

			opts := structs.AppUpdateOptions{Parameters: tc.set}
			if tc.set == nil {
				opts.Lock = options.Bool(true)
			}

			require.NoError(t, p.AppUpdate("app1", opts))
			require.Equal(t, tc.want, timeout)
		})
	}
}

func TestEnvironmentScopeProcessRun(t *testing.T) {
	const manifestScoped = "services:\n  web:\n    build: .\n    environment:\n      - A\n"

	for _, scope := range []string{"", "service"} {
		t.Run(fmt.Sprintf("scope %q", scope), func(t *testing.T) {
			p, kk, kc := minimalProvider(t)
			p.Engine = envScopeEngine{&cxmock.TestEngine{}}
			createAppNamespace(t, kk, "rack1", "app1")
			createBuild(t, kc, "rack1-app1", "build1")

			patch := fmt.Sprintf(`{"metadata":{"annotations":{"convox.com/params":%q}}}`, fmt.Sprintf(`{"EnvironmentScope":%q}`, scope))
			_, err := kk.CoreV1().Namespaces().Patch(context.TODO(), "rack1-app1", types.MergePatchType, []byte(patch), am.PatchOptions{})
			require.NoError(t, err)

			_, err = kc.ConvoxV1().Releases("rack1-app1").Create(&ca.Release{
				ObjectMeta: am.ObjectMeta{Name: "rel1"},
				Spec: ca.ReleaseSpec{
					Build:    "build1",
					Created:  "20200101.000000.000000000",
					Env:      "A=1\nB=2",
					Manifest: manifestScoped,
				},
			})
			require.NoError(t, err)

			spec := runAndGetPodSpec(t, p, kk, "app1", "web", structs.ProcessRunOptions{Release: options.String("rel1")})

			env := map[string]string{}
			for _, ev := range spec.Containers[0].Env {
				env[ev.Name] = ev.Value
			}

			require.Equal(t, "1", env["A"])
			require.Equal(t, "web", env["SERVICE"])

			b, ok := env["B"]
			require.Equal(t, scope == "", ok)
			if ok {
				require.Equal(t, "2", b)
			}
		})
	}
}
