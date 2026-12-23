package k8s

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/mock"
	"github.com/convox/convox/pkg/structs"
	tmock "github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	ac "k8s.io/api/core/v1"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const floatVersionManifest = "resources:\n  db:\n    type: mysql\n    options:\n      version: 8.0\nservices:\n  web:\n    build: .\n    resources:\n      - db\n"

const floatVersionLine = `resource db: version 8.0 without quotes is read as 8 for an existing resource, as on earlier rack versions, and runs mysql:8. Write 8 to keep that, or "8.0" in quotes to run mysql:8.0, which must be able to read the existing data`

type stateLogEngine struct {
	mock.TestEngine
	err   error
	lines []string
}

func (e *stateLogEngine) Log(app, stream string, _ time.Time, message string) error {
	e.lines = append(e.lines, app+" "+stream+" "+message)
	return e.err
}

func queuedStateLines(tid string) []string {
	lines := tempRdsEventLogStore.Get(tid, "app1")
	tempRdsEventLogStore.Reset(tid, "app1")

	return lines
}

func writtenResource(t *testing.T, typ, version string) manifest.Resource {
	t.Helper()

	m, err := manifest.Load([]byte(fmt.Sprintf("resources:\n  db:\n    type: %s\n    options:\n      version: %s\n", typ, version)), map[string]string{})
	require.NoError(t, err)

	return m.Resources[0]
}

func resourceLookups(kk *fake.Clientset) []string {
	lookups := []string{}

	for _, a := range kk.Actions() {
		lookups = append(lookups, a.GetVerb()+" "+a.GetResource().Resource)
	}

	return lookups
}

func floatVersionPromoteProvider(t *testing.T, apply error) (*Provider, *stateLogEngine) {
	t.Helper()
	t.Setenv("TEST", "true")

	p, kk, kc := minimalProvider(t)

	_, err := kk.CoreV1().Namespaces().Create(context.TODO(), &ac.Namespace{ObjectMeta: am.ObjectMeta{Name: p.Namespace}}, am.CreateOptions{})
	require.NoError(t, err)
	require.NoError(t, p.Initialize(structs.ProviderOptions{}))

	e := &stateLogEngine{}
	p.Engine = e

	createAppNamespace(t, kk, "rack1", "app1")
	t.Cleanup(SetReleasePromoteWatchPollIntervalForTest(20 * time.Millisecond))
	t.Cleanup(func() {
		require.Eventually(t, func() bool { return !releasePromoteWatchSlotHeldForTest("app1", "rel2") }, 5*time.Second, 10*time.Millisecond)
	})
	setAppStatus(t, kk, "rack1-app1", "Running")
	setAppRelease(t, kk, "rack1-app1", "rel1")
	createBuild(t, kc, "rack1-app1", "build1")
	createRelease(t, kc, "rack1-app1", "rel1", floatVersionManifest)
	createRelease(t, kc, "rack1-app1", "rel2", floatVersionManifest)

	_, err = kk.AppsV1().Deployments("rack1-app1").Create(context.TODO(), resourceDeployment("db", "mysql:8"), am.CreateOptions{})
	require.NoError(t, err)

	aa, ok := p.Atom.(*atom.MockInterface)
	require.True(t, ok)
	aa.On("Apply", tmock.Anything, tmock.Anything, tmock.Anything).Return(apply).Maybe()

	queuedStateLines("")

	return p, e
}

func TestReleaseTemplateResourceFloatVersionOnExistingResource(t *testing.T) {
	tests := []struct {
		typ     string
		version string
		float   string
		line    string
	}{
		{"mysql", "8.0", "8", floatVersionLine},
		{"mariadb", "10.10", "10.1", `resource db: version 10.10 without quotes is read as 10.1 for an existing resource, as on earlier rack versions, and runs mariadb:10.1. Write 10.1 to keep that, or "10.10" in quotes to run mariadb:10.10, which must be able to read the existing data`},
		{"postgres", "16.10", "16.1", `resource db: version 16.10 without quotes is read as 16.1 for an existing resource, as on earlier rack versions, and runs postgres:16.1. Write 16.1 to keep that, or "16.10" in quotes to run postgres:16.10, which must be able to read the existing data`},
		{"postgis", "16.0", "16", `resource db: version 16.0 without quotes is read as 16 for an existing resource, as on earlier rack versions, and runs postgis/postgis:16. Write 16 to keep that, or "16.0" in quotes to run postgis/postgis:16.0, which must be able to read the existing data`},
		{"redis", "7.0", "7", `resource db: version 7.0 without quotes is read as 7 for an existing resource, as on earlier rack versions, and runs redis:7. Write 7 to keep that, or "7.0" in quotes to run redis:7.0`},
		{"memcached", "1.60", "1.6", `resource db: version 1.60 without quotes is read as 1.6 for an existing resource, as on earlier rack versions, and runs memcached:1.6. Write 1.6 to keep that, or "1.60" in quotes to run memcached:1.60`},
	}

	for _, tt := range tests {
		for _, prefix := range []string{"", testEcrPrefix} {
			for _, digest := range []string{"", "@sha256:0123abcd"} {
				t.Run(fmt.Sprintf("%s %s %s%s", tt.typ, tt.version, prefix, digest), func(t *testing.T) {
					queuedStateLines("")

					image := resourceImage(prefix, tt.typ, tt.float)
					p, kk := resourceRenderProvider(prefix, resourceDeployment("db", image+digest), resourcePVC("db"))

					out, err := renderResource(t, p, writtenResource(t, tt.typ, tt.version))
					require.NoError(t, err)
					require.Contains(t, out, "image: "+image+"\n")
					require.Equal(t, []string{"get deployments"}, resourceLookups(kk))
					require.Equal(t, []string{tt.line}, queuedStateLines(""))
				})
			}
		}
	}

	bare := resourceDeployment("db", "mysql:8")
	bare.Spec.Template.Spec.Containers = nil

	states := []struct {
		name    string
		typ     string
		version string
		objs    []runtime.Object
		want    string
		lookups []string
	}{
		{"at a newer version", "mysql", "8.0", []runtime.Object{resourceDeployment("db", "mysql:8.4"), resourcePVC("db")}, "mysql:8", []string{"get deployments"}},
		{"at an older version", "mysql", "8.0", []runtime.Object{resourceDeployment("db", "mysql:5.7"), resourcePVC("db")}, "mysql:8", []string{"get deployments"}},
		{"at the previous minor", "postgres", "16.10", []runtime.Object{resourceDeployment("db", "postgres:16.9"), resourcePVC("db")}, "postgres:16.1", []string{"get deployments"}},
		{"another image", "mysql", "8.0", []runtime.Object{resourceDeployment("db", "myorg/custom:8"), resourcePVC("db")}, "mysql:8", []string{"get deployments"}},
		{"digest only image", "mysql", "8.0", []runtime.Object{resourceDeployment("db", "mysql@sha256:0123abcd"), resourcePVC("db")}, "mysql:8", []string{"get deployments"}},
		{"deployment without containers", "mysql", "8.0", []runtime.Object{bare, resourcePVC("db")}, "mysql:8", []string{"get deployments"}},
		{"volume without a deployment", "mysql", "8.0", []runtime.Object{resourcePVC("db")}, "mysql:8", []string{"get deployments", "get persistentvolumeclaims"}},
		{"redis without its volume", "redis", "7.0", []runtime.Object{resourceDeployment("db", "redis:6")}, "redis:7", []string{"get deployments"}},
	}

	for _, tt := range states {
		t.Run(tt.name, func(t *testing.T) {
			queuedStateLines("")

			p, kk := resourceRenderProvider("", tt.objs...)

			out, err := renderResource(t, p, writtenResource(t, tt.typ, tt.version))
			require.NoError(t, err)
			require.Contains(t, out, "image: "+tt.want+"\n")
			require.Equal(t, tt.lookups, resourceLookups(kk))
			require.Len(t, queuedStateLines(""), 1)
		})
	}
}

func TestReleaseTemplateResourceFloatVersionForTenant(t *testing.T) {
	queuedStateLines("")
	queuedStateLines("t1")

	d := resourceDeployment("db", "mysql:8")
	d.Namespace = "rack1-t1-app1"

	p, _ := resourceRenderProvider("", d)
	p.ctx = context.WithValue(context.Background(), structs.ConvoxTIDCtxKey, "t1")

	out, err := renderResource(t, p, writtenResource(t, "mysql", "8.0"))
	require.NoError(t, err)
	require.Contains(t, out, "image: mysql:8\n")
	require.Empty(t, queuedStateLines(""))
	require.Equal(t, []string{floatVersionLine}, queuedStateLines("t1"))
}

func TestReleaseTemplateResourceUsesWrittenVersion(t *testing.T) {
	newData := []string{"get deployments", "get persistentvolumeclaims"}
	found := []string{"get deployments"}

	tests := []struct {
		name    string
		typ     string
		version string
		prefix  string
		objs    []runtime.Object
		want    string
		lookups []string
	}{
		{"new resource", "mysql", "8.0", "", nil, "mysql:8.0", newData},
		{"new resource with prefix", "mysql", "8.0", testEcrPrefix, nil, testEcrPrefix + "/library/mysql:8.0", newData},
		{"new resource without a volume", "redis", "7.0", "", nil, "redis:7.0", found},
		{"new redis beside a leftover volume", "redis", "7.0", "", []runtime.Object{resourcePVC("db")}, "redis:7.0", found},
		{"already at the written version", "mysql", "8.0", "", []runtime.Object{resourceDeployment("db", "mysql:8.0"), resourcePVC("db")}, "mysql:8.0", found},
		{"already at the written version with a digest", "mysql", "8.0", "", []runtime.Object{resourceDeployment("db", "mysql:8.0@sha256:0123abcd"), resourcePVC("db")}, "mysql:8.0", found},
		{"already at the written version with prefix", "mysql", "8.0", testEcrPrefix, []runtime.Object{resourceDeployment("db", testEcrPrefix+"/library/mysql:8.0"), resourcePVC("db")}, testEcrPrefix + "/library/mysql:8.0", found},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queuedStateLines("")

			p, kk := resourceRenderProvider(tt.prefix, tt.objs...)

			out, err := renderResource(t, p, writtenResource(t, tt.typ, tt.version))
			require.NoError(t, err)
			require.Contains(t, out, "image: "+tt.want+"\n")
			require.Equal(t, tt.lookups, resourceLookups(kk))
			require.Empty(t, queuedStateLines(""))
		})
	}
}

func TestReleaseTemplateResourceVersionWithoutLookup(t *testing.T) {
	tests := []struct {
		typ     string
		version string
		running string
		want    string
	}{
		{"mysql", `"8.0"`, "mysql:8", "mysql:8.0"},
		{"mysql", `'8.0'`, "mysql:8", "mysql:8.0"},
		{"postgres", `"16.10"`, "postgres:16.1", "postgres:16.10"},
		{"redis", `"7.0"`, "redis:7", "redis:7.0"},
		{"mysql", "8.4", "mysql:8", "mysql:8.4"},
		{"mysql", "8", "mysql:8.0", "mysql:8"},
		{"mysql", "8.0.40", "mysql:8", "mysql:8.0.40"},
		{"postgres", "16", "postgres:16.1", "postgres:16"},
		{"postgres", "16-trixie", "postgres:16", "postgres:16-trixie"},
	}

	for _, tt := range tests {
		t.Run(tt.typ+" "+tt.version, func(t *testing.T) {
			queuedStateLines("")

			p, kk := resourceRenderProvider("", resourceDeployment("db", tt.running), resourcePVC("db"))

			out, err := renderResource(t, p, writtenResource(t, tt.typ, tt.version))
			require.NoError(t, err)
			require.Contains(t, out, "image: "+tt.want+"\n")
			require.Empty(t, kk.Actions())
			require.Empty(t, queuedStateLines(""))
		})
	}
}

func TestReleaseTemplateResourceFloatVersionLookupError(t *testing.T) {
	failing := func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, fmt.Errorf("api unavailable")
	}

	for _, lookup := range []string{"deployments", "persistentvolumeclaims"} {
		p, kk := resourceRenderProvider("")
		kk.PrependReactor("get", lookup, failing)
		_, err := renderResource(t, p, writtenResource(t, "mysql", "8.0"))
		require.ErrorContains(t, err, "api unavailable", lookup)

		p, kk = resourceRenderProvider("")
		kk.PrependReactor("get", lookup, failing)
		out, err := renderResource(t, p, writtenResource(t, "mysql", "8.4"))
		require.NoError(t, err)
		require.Contains(t, out, "image: mysql:8.4\n")
	}

	p, kk := resourceRenderProvider("")
	kk.PrependReactor("get", "persistentvolumeclaims", failing)
	out, err := renderResource(t, p, writtenResource(t, "redis", "7.0"))
	require.NoError(t, err)
	require.Contains(t, out, "image: redis:7.0\n")
}

func TestReleasePromoteWritesFloatVersionLine(t *testing.T) {
	want := []string{"app1 system/k8s/state " + floatVersionLine}

	t.Run("promote applies", func(t *testing.T) {
		p, e := floatVersionPromoteProvider(t, nil)

		require.NoError(t, p.ReleasePromote("app1", "rel2", structs.ReleasePromoteOptions{}))
		require.Equal(t, want, e.lines)
		require.Empty(t, queuedStateLines(""))
	})

	t.Run("promote fails", func(t *testing.T) {
		p, e := floatVersionPromoteProvider(t, fmt.Errorf("apply refused"))

		require.ErrorContains(t, p.ReleasePromote("app1", "rel2", structs.ReleasePromoteOptions{}), "apply refused")
		require.Equal(t, want, e.lines)
		require.Empty(t, queuedStateLines(""))
	})

	t.Run("log write fails", func(t *testing.T) {
		p, e := floatVersionPromoteProvider(t, nil)
		e.err = fmt.Errorf("log unavailable")

		require.NoError(t, p.ReleasePromote("app1", "rel2", structs.ReleasePromoteOptions{}))
		require.Equal(t, want, e.lines)
	})
}
