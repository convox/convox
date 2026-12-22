package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/mock"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	ca "github.com/convox/convox/provider/k8s/pkg/apis/convox/v1"
	tmock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	appImageRepo    = "123456789012.dkr.ecr.us-east-1.amazonaws.com/rack1/"
	appImageRefusal = "belongs to another app, which is not allowed while build_registry_scope=app"
)

type repositoryEngine struct {
	*mock.TestEngine
}

func (repositoryEngine) RepositoryHost(app string) (string, bool, error) {
	return appImageRepo + app, true, nil
}

func (repositoryEngine) RegistryAuth(host, username, password string) (string, string, error) {
	if username == "" && host == "123456789012.dkr.ecr.us-east-1.amazonaws.com" {
		return "AWS", "role", nil
	}
	return username, password, nil
}

func TestReleasePromote_OtherAppImage(t *testing.T) {
	const manifest = `services:
  web:
    build: .
    initContainer:
      image: %s
      command: "true"
resources:
  cache:
    type: redis
    image: %s
`

	tests := []struct {
		name    string
		scope   string
		init    string
		cache   string
		release string
		opts    structs.ReleasePromoteOptions
		want    string
	}{
		{name: "rack", scope: "rack", init: appImageRepo + "b:web.B1", cache: appImageRepo + "b:web.B1", release: "rel2"},
		{name: "unset", init: appImageRepo + "b:web.B1", cache: "redis:7", release: "rel2"},
		{name: "app, own and public images", scope: "app", init: appImageRepo + "app1:web.B1", cache: "redis:7", release: "rel2"},
		{name: "app, init container", scope: "app", init: appImageRepo + "b:web.B1", cache: "redis:7", release: "rel2", want: "service web: initContainer: image " + appImageRepo + "b:web.B1 " + appImageRefusal},
		{name: "app, resource", scope: "app", init: "busybox", cache: appImageRepo + "b:web.B1", release: "rel2", want: "resource cache: image " + appImageRepo + "b:web.B1 " + appImageRefusal},
		{name: "app, force", scope: "app", init: appImageRepo + "b:web.B1", cache: "redis:7", release: "rel2", opts: structs.ReleasePromoteOptions{Force: options.Bool(true)}, want: appImageRefusal},
		{name: "app, current release", scope: "app", init: appImageRepo + "b:web.B1", cache: "redis:7", release: "rel1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, aa := snippetPromoteProvider(t, false, "add_header X 1;")
			p.Engine = repositoryEngine{&mock.TestEngine{}}
			p.BuildRegistryScope = tt.scope

			r, err := p.Convox.ConvoxV1().Releases("rack1-app1").Get(tt.release, am.GetOptions{})
			require.NoError(t, err)
			r.Spec.Manifest = fmt.Sprintf(manifest, tt.init, tt.cache)
			_, err = p.Convox.ConvoxV1().Releases("rack1-app1").Update(r)
			require.NoError(t, err)

			err = p.ReleasePromote("app1", tt.release, tt.opts)
			if tt.want == "" {
				require.NoError(t, err)
				aa.AssertCalled(t, "Apply", tmock.Anything, tmock.Anything, tmock.Anything)
				return
			}
			require.ErrorContains(t, err, tt.want)
			aa.AssertNotCalled(t, "Apply", tmock.Anything, tmock.Anything, tmock.Anything)
		})
	}
}

func TestProcessRun_OtherAppImage(t *testing.T) {
	tests := []struct {
		scope string
		app   string
		image string
		ok    bool
	}{
		{"", "app2", appImageRepo + "b:web.B1", true},
		{"rack", "app2", appImageRepo + "b:web.B1", true},
		{"app", "app2", "python:3.12", true},
		{"app", "app2", appImageRepo + "app2:web.B1", true},
		{"app", "app2", appImageRepo + "b:web.B1", false},
		{"app", "app2", appImageRepo + "convox-snapshots:snapshot.B1", false},
		{"app", "convox-sandboxes", "python:3.12", true},
		{"app", "convox-sandboxes", appImageRepo + "convox-sandboxes:web.B1", true},
		{"app", "convox-sandboxes", appImageRepo + "convox-snapshots:snapshot.B1", true},
		{"app", "convox-sandboxes", appImageRepo + "b:web.B1", false},
	}

	for _, tt := range tests {
		t.Run(tt.scope+" "+tt.app+" "+tt.image, func(t *testing.T) {
			p, kk, _ := minimalProvider(t)
			p.Engine = repositoryEngine{&mock.TestEngine{}}
			p.BuildRegistryScope = tt.scope
			ma, ok := p.Atom.(*atom.MockInterface)
			require.True(t, ok)
			ma.On("Status", "rack1-"+tt.app, "app").Return("Running", "", nil)
			createAppNamespace(t, kk, "rack1", tt.app)

			_, err := p.ProcessRun(tt.app, "sbx", structs.ProcessRunOptions{
				Image:   options.String(tt.image),
				Command: options.String("true"),
				Labels:  options.String(SandboxLabel + "=true," + SandboxIDLabel + "=sbx-1"),
			})
			if tt.ok {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, "service sbx: image "+tt.image+" "+appImageRefusal)

			pods, err := kk.CoreV1().Pods("rack1-"+tt.app).List(context.TODO(), am.ListOptions{})
			require.NoError(t, err)
			require.Empty(t, pods.Items)
		})
	}
}

func TestBuildImportImage_OtherAppImage(t *testing.T) {
	const manifest = "services:\n  web:\n    image: %s\n"

	tests := []struct {
		name    string
		image   string
		service string
		want    string
	}{
		{"requested image", appImageRepo + "b:web.B1", "redis:7", "build build1: image " + appImageRepo + "b:web.B1 " + appImageRefusal},
		{"service image", "redis:7", appImageRepo + "b:web.B1", "service web: image " + appImageRepo + "b:web.B1 " + appImageRefusal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, kk, kc := minimalProvider(t)
			p.Engine = repositoryEngine{&mock.TestEngine{}}
			p.BuildRegistryScope = "app"
			createAppNamespace(t, kk, "rack1", "app1")

			_, err := kc.ConvoxV1().Builds("rack1-app1").Create(&ca.Build{
				ObjectMeta: am.ObjectMeta{Name: "build1", Labels: map[string]string{"app": "app1"}},
				Spec:       ca.BuildSpec{Status: "created", Manifest: fmt.Sprintf(manifest, tt.service), Started: "20200101.000000.000000000", Ended: "20200101.000000.000000000"},
			})
			require.NoError(t, err)

			require.ErrorContains(t, p.BuildImportImage("app1", "build1", tt.image, structs.BuildImportImageOptions{}), tt.want)

			b, err := kc.ConvoxV1().Builds("rack1-app1").Get("build1", am.GetOptions{})
			require.NoError(t, err)
			require.Equal(t, "created", b.Spec.Status)
		})
	}
}

func TestBuildCreate_RegistryScope(t *testing.T) {
	const (
		unmarked = `{"123456789012.dkr.ecr.us-east-1.amazonaws.com":{"Username":"AWS","Password":"role"},` +
			`"123456789012.dkr.ecr.us-east-1.amazonaws.com/rack1/app1":{"Username":"un1","Password":"pw1"},` +
			`"registry.example.org":{"Username":"u","Password":"p"}}`
		marked = `{"123456789012.dkr.ecr.us-east-1.amazonaws.com":{"Username":"AWS","Password":"role","Rack":true},` +
			`"123456789012.dkr.ecr.us-east-1.amazonaws.com/rack1/app1":{"Username":"un1","Password":"pw1","Rack":true},` +
			`"registry.example.org":{"Username":"u","Password":"p"}}`
	)

	for scope, want := range map[string]string{"": unmarked, "rack": unmarked, "app": marked} {
		t.Run("scope "+scope, func(t *testing.T) {
			p, kk := nativeBuildProvider(t, "")
			p.Engine = repositoryEngine{&mock.TestEngine{}}
			p.BuildRegistryScope = scope

			for _, r := range [][3]string{{"123456789012.dkr.ecr.us-east-1.amazonaws.com", "", ""}, {"registry.example.org", "u", "p"}} {
				_, err := p.RegistryAdd(r[0], r[1], r[2])
				require.NoError(t, err)
			}

			_, err := p.BuildCreate("app1", "object://app1/object.tgz", structs.BuildCreateOptions{})
			require.NoError(t, err)

			pd, err := kk.CoreV1().Pods("rack1-app1").Get(context.TODO(), "build-abcde", am.GetOptions{})
			require.NoError(t, err)

			env := podEnv(pd)
			require.True(t, json.Valid([]byte(env["BUILD_AUTH"])))
			require.Equal(t, want, env["BUILD_AUTH"])

			got, ok := env["BUILD_REGISTRY_SCOPE"]
			require.Equal(t, scope == "app", ok)
			if ok {
				require.Equal(t, "app", got)
			}
		})
	}
}
