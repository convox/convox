package build_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/convox/convox/pkg/build"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/exec"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	policyDenied  = "error: failed to solve: could not resolve image due to policy: source denied by policy\n"
	policyRefusal = "an image in this build belongs to another app, which is not allowed while build_registry_scope=app"
)

func policyFile(args []string) string {
	i := slices.Index(args, "--source-policy-file")
	if i < 0 {
		return ""
	}
	return args[i+1]
}

func TestBuildSourcePolicy(t *testing.T) {
	for _, scope := range []string{"", "rack", "app"} {
		t.Run("scope "+scope, func(t *testing.T) {
			t.Setenv("PROVIDER", "do")
			t.Setenv("BUILD_REGISTRY_SCOPE", scope)

			opts := nativeSource(t, oneService, map[string]string{"Dockerfile": "FROM alpine\n"})
			opts.Push = "registry.test.com/app1"

			testBuild(t, opts, bkEngine, func(b *build.Build, p *structs.MockProvider, e *exec.MockInterface, out *bytes.Buffer) {
				nativeProvider(p, false)

				file := ""
				run := make([]any, 0, 24)
				run = append(run, mock.Anything, "buildctl")
				n := 16
				if scope == "app" {
					n += 2
				}
				for range n {
					run = append(run, mock.Anything)
				}
				e.On("Run", run...).Return(fmt.Errorf("exit status 1")).Run(func(args mock.Arguments) {
					list := []string{}
					for _, a := range args[2:] {
						s, ok := a.(string)
						require.True(t, ok)
						list = append(list, s)
					}
					if file = policyFile(list); file != "" {
						data, err := os.ReadFile(file)
						require.NoError(t, err)
						require.Contains(t, string(data), `registry\\.test\\.com(:443)?/app1(`)
					}

					w, ok := args.Get(0).(io.Writer)
					require.True(t, ok)
					fmt.Fprint(w, policyDenied)
				}).Once()

				err := b.Execute()
				if scope != "app" {
					require.EqualError(t, err, "exit status 1")
					require.Empty(t, file)
					return
				}
				require.ErrorContains(t, err, policyRefusal)
				require.NotEmpty(t, file)
				_, err = os.Stat(file)
				require.ErrorIs(t, err, os.ErrNotExist)
			})
		})
	}
}

func TestBuildNativeSourcePolicy(t *testing.T) {
	helperEnv(t)
	t.Setenv("BUILD_REGISTRY_SCOPE", "app")

	for _, denied := range []bool{false, true} {
		t.Run(fmt.Sprintf("denied %t", denied), func(t *testing.T) {
			c := &commands{}
			if denied {
				c.build = func(_ context.Context, w io.Writer, _ bool, _ string) error {
					fmt.Fprint(w, policyDenied)
					return fmt.Errorf("exit status 1")
				}
			}
			build.StubCommands(t, c.run)

			opts := nativeSource(t, oneService, map[string]string{"Dockerfile": "FROM alpine\n"})
			opts.Push = "registry.test.com/app1"

			testBuild(t, opts, bkEngine, func(b *build.Build, p *structs.MockProvider, e *exec.MockInterface, out *bytes.Buffer) {
				nativeProvider(p, !denied)
				if !denied {
					e.On("Execute", "skopeo", "inspect", "--config", "docker://registry.test.com/app1:web.build1").Return(fxSkopeoInspect(), nil)
				}

				err := b.Execute()
				if denied {
					require.ErrorContains(t, err, policyRefusal)
					return
				}
				require.NoError(t, err)

				local, remote := c.invocations()
				require.NotEmpty(t, policyFile(local["amd64"]))
				require.Equal(t, policyFile(local["amd64"]), policyFile(remote["arm64"]))
				require.Empty(t, policyFile(local["amd64,arm64"]))
			})
		})
	}
}
