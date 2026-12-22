package build_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/convox/convox/pkg/build"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/exec"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestBuildResourceNameWarning(t *testing.T) {
	const single = oneService + "resources:\n  pg14:\n    type: postgres\n"
	const pair = single + "  pg16:\n    type: postgres\n"
	const warning = "WARNING: resources pg14 and pg16 differ only in digits"

	tests := []struct {
		name     string
		engine   build.Engine
		manifest string
		want     int
	}{
		{"DockerPair", dockerEngine, pair, 1},
		{"DockerSingle", dockerEngine, single, 0},
		{"BuildKitPair", bkEngine, pair, 1},
		{"BuildKitSingle", bkEngine, single, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// no Dockerfile, so the build stops once the manifest is read
			opts := nativeSource(t, tt.manifest, nil)

			testBuild(t, opts, tt.engine, func(b *build.Build, p *structs.MockProvider, _ *exec.MockInterface, out *bytes.Buffer) {
				var stored []byte

				p.On("BuildGet", "app1", "build1").Return(fxBuildStarted(), nil).Once()
				p.On("BuildUpdate", "app1", "build1", mock.Anything).Return(fxBuildStarted(), nil)
				p.On("ReleaseList", "app1", structs.ReleaseListOptions{Limit: options.Int(1)}).Return(structs.Releases{}, nil)
				p.On("EventSend", "build:create", mock.Anything).Return(nil)
				p.On("ObjectStore", "app1", "build/build1/logs", mock.Anything, structs.ObjectStoreOptions{}).Return(fxObject(), nil).Run(func(args mock.Arguments) {
					r, ok := args.Get(2).(io.Reader)
					require.True(t, ok)
					data, err := io.ReadAll(r)
					require.NoError(t, err)
					stored = data
				})

				require.ErrorContains(t, b.Execute(), "Dockerfile")
				require.Equal(t, tt.want, bytes.Count(out.Bytes(), []byte(warning)))
				require.Equal(t, tt.want, bytes.Count(stored, []byte(warning)))
			})
		})
	}
}
