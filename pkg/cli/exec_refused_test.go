package cli_test

import (
	"io"
	"strings"
	"testing"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/sdk"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestExecRefusedByTheRackSaysNothingAboutARunningCommand(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		opts := structs.ProcessExecOptions{Tty: options.Bool(false)}
		i.On("ProcessExec", "app1", "0123456789", "bash", mock.Anything, opts).Return(0, sdk.ErrExecIncomplete).Run(func(args mock.Arguments) {
			args.Get(3).(io.Writer).Write([]byte("ERROR: exec and file copy are not available on build processes\n")) //nolint:errcheck // mock type assertion
		})

		res, err := testExecute(e, "exec 0123456789 bash -a app1", strings.NewReader(""))
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		require.Equal(t, "ERROR: exec and file copy are not available on build processes\n", res.Stdout)
		require.NotContains(t, res.Stderr, "retrying could run it twice")
	})
}

func TestExecCutAfterOutputStillWarns(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		opts := structs.ProcessExecOptions{Tty: options.Bool(false)}
		i.On("ProcessExec", "app1", "0123456789", "bash", mock.Anything, opts).Return(0, sdk.ErrExecIncomplete).Run(func(args mock.Arguments) {
			args.Get(3).(io.Writer).Write([]byte("migrating\nERROR: relation exists\n")) //nolint:errcheck // mock type assertion
		})

		res, err := testExecute(e, "exec 0123456789 bash -a app1", strings.NewReader(""))
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		require.Contains(t, res.Stderr, "retrying could run it twice")
	})
}
