package k8s_test

import (
	"context"
	"testing"

	"github.com/convox/convox/pkg/atom"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	shellquote "github.com/kballard/go-shellquote"
	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestBuildCreateArgsWithoutTid(t *testing.T) {
	cases := []struct {
		arg   string
		words []string
	}{
		{`A=$(RACK_URL)`, []string{`A=$$(RACK_URL)`}},
		{`B=$\(RACK_URL)`, []string{`B=$$(RACK_URL)`}},
		{`C=$"("RACK_URL)`, []string{`C=$$(RACK_URL)`}},
		{`D='$'$(RACK_URL)`, []string{`D=$$(RACK_URL)`}},
		{`E=$(BUILD_AUTH)`, []string{`E=$$(BUILD_AUTH)`}},
		{`F=$(BUILD_ID)`, []string{`F=$(BUILD_ID)`}},
		{`G=a$$b`, []string{`G=a$$b`}},
		{`H="a b"`, []string{`H=a b`}},
		{`I=a\ b`, []string{`I=a b`}},
		{`J=1 -manifest other.yml`, []string{`J=1`, `-manifest`, `other.yml`}},
		{`K=$(RACK_URL`, []string{`K=$(RACK_URL`}},
		{`L=`, []string{`L=`}},
		{`M=''`, []string{`M=`}},
		{`N=~/x*?[a]{b}|&;<>!`, []string{`N=~/x*?[a]{b}|&;<>!`}},
	}

	testProvider(t, func(p *k8s.Provider) {
		kk, ok := p.Cluster.(*fake.Clientset)
		require.True(t, ok)
		aa, ok := p.Atom.(*atom.MockInterface)
		require.True(t, ok)
		aa.On("Status", "rack1-app1", "app").Return("Creating", "R1234567", nil)

		require.NoError(t, appCreate(kk, "rack1", "app1"))

		args := []string{}
		want := []string{"build", "-method", "tgz", "-cache", "true"}
		for _, c := range cases {
			args = append(args, c.arg)
			want = append(append(want, "-build-args"), c.words...)
		}

		_, err := p.BuildCreate("app1", "object://app1/object.tgz", structs.BuildCreateOptions{
			BuildArgs: &args,
			GitSha:    options.String("$(BUILD_AUTH)"),
			Manifest:  options.String("$(BUILD_ID).yml"),
		})
		require.NoError(t, err)

		pods, err := kk.CoreV1().Pods(p.ProcessBuildNamespaceForTest("app1")).List(context.TODO(), am.ListOptions{})
		require.NoError(t, err)
		require.Len(t, pods.Items, 1)

		c := pods.Items[0].Spec.Containers[0]
		require.Equal(t, want, c.Args)

		envs := map[string]string{}
		for _, e := range c.Env {
			envs[e.Name] = e.Value
		}
		require.Equal(t, "$$(BUILD_AUTH)", envs["BUILD_GIT_SHA"])
		require.Equal(t, "$(BUILD_ID).yml", envs["BUILD_MANIFEST"])
	})
}

func TestBuildCreateOrdinaryArgsReachPodAsWritten(t *testing.T) {
	args := []string{
		`A=1`,
		`B=$HOME`,
		`C=$(BUILD_ID)-$(BUILD_GIT_SHA)`,
		`D=a$$b$$$c`,
		`E="two words" F='single $(BUILD_APP)'`,
		`G=example.org/path?q=$(X)&r=a$b`,
		`H=tab\	and\ space`,
		`I=é$(é)`,
		`J=$(`,
		`K=$)($`,
		`BUILD_ID`,
		`L=RACK_URL BUILD_AUTH (RACK_URL) $RACK_URL ${RACK_URL}`,
	}

	testProvider(t, func(p *k8s.Provider) {
		kk, ok := p.Cluster.(*fake.Clientset)
		require.True(t, ok)
		aa, ok := p.Atom.(*atom.MockInterface)
		require.True(t, ok)
		aa.On("Status", "rack1-app1", "app").Return("Creating", "R1234567", nil)

		require.NoError(t, appCreate(kk, "rack1", "app1"))

		raw := "build -method tgz -cache true"
		for _, arg := range args {
			raw += " -build-args " + arg
		}

		want, err := shellquote.Split(raw)
		require.NoError(t, err)

		_, err = p.BuildCreate("app1", "object://app1/object.tgz", structs.BuildCreateOptions{
			BuildArgs: &args,
			GitSha:    options.String("$(BUILD_ID)$$"),
			Manifest:  options.String("$(BUILD_APP).yml"),
		})
		require.NoError(t, err)

		pods, err := kk.CoreV1().Pods(p.ProcessBuildNamespaceForTest("app1")).List(context.TODO(), am.ListOptions{})
		require.NoError(t, err)
		require.Len(t, pods.Items, 1)

		c := pods.Items[0].Spec.Containers[0]
		require.Equal(t, want, c.Args)

		envs := map[string]string{}
		for _, e := range c.Env {
			envs[e.Name] = e.Value
		}
		require.Equal(t, "$(BUILD_ID)$$", envs["BUILD_GIT_SHA"])
		require.Equal(t, "$(BUILD_APP).yml", envs["BUILD_MANIFEST"])
	})
}

func TestBuildCreateRejectsUnbalancedBuildArgs(t *testing.T) {
	testProvider(t, func(p *k8s.Provider) {
		kk, ok := p.Cluster.(*fake.Clientset)
		require.True(t, ok)
		aa, ok := p.Atom.(*atom.MockInterface)
		require.True(t, ok)
		aa.On("Status", "rack1-app1", "app").Return("Creating", "R1234567", nil)

		require.NoError(t, appCreate(kk, "rack1", "app1"))

		_, err := p.BuildCreate("app1", "object://app1/object.tgz", structs.BuildCreateOptions{
			BuildArgs: &[]string{`X="unterminated`},
		})
		require.Error(t, err)

		pods, err := kk.CoreV1().Pods(p.ProcessBuildNamespaceForTest("app1")).List(context.TODO(), am.ListOptions{})
		require.NoError(t, err)
		require.Empty(t, pods.Items)
	})
}
