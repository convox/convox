package cli_test

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
)

func rawLogs(s string) io.ReadCloser {
	return io.NopCloser(strings.NewReader(s))
}

func TestLogsRefused(t *testing.T) {
	cases := []struct {
		name   string
		app    string
		stream io.ReadCloser
		stdout string
	}{
		{"invalid app name", "*", rawLogs("ERROR: invalid app name\n"), "ERROR: invalid app name"},
		{"reserved app", "system", rawLogs("ERROR: app name is reserved\n"), "ERROR: app name is reserved"},
		{"no trailing newline", "*", rawLogs("ERROR: invalid app name"), "ERROR: invalid app name"},
		{"read a byte at a time", "*", io.NopCloser(iotest.OneByteReader(strings.NewReader("ERROR: invalid app name\n"))), "ERROR: invalid app name"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("AppLogs", tc.app, structs.LogsOptions{Prefix: options.Bool(true)}).Return(tc.stream, nil)

				res, err := testExecute(e, fmt.Sprintf("logs -a %s", tc.app), nil)
				require.NoError(t, err)
				require.Equal(t, 1, res.Code)
				res.RequireStderr(t, []string{""})
				res.RequireStdout(t, []string{tc.stdout})
			})
		})
	}
}

func TestLogsRefusedNoFollow(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppLogs", "system", structs.LogsOptions{Follow: options.Bool(false), Prefix: options.Bool(true)}).Return(rawLogs("ERROR: app name is reserved\n"), nil)

		res, err := testExecute(e, "logs -a system --no-follow", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"ERROR: app name is reserved"})
	})
}

func TestLogsRefusedTail(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppLogs", "app1", structs.LogsOptions{Prefix: options.Bool(true), Tail: options.Int(20000)}).Return(rawLogs("error: tail cannot be more than 10000 lines\n"), nil)

		res, err := testExecute(e, "logs -a app1 --tail 20000", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"error: tail cannot be more than 10000 lines"})
	})
}

func TestLogsServiceRefused(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("ServiceLogs", "app1", "web", structs.LogsOptions{Prefix: options.Bool(true)}).Return(rawLogs("ERROR: no resources found in rack-app1 namespace\n"), nil)

		res, err := testExecute(e, "logs -a app1 -s web", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"ERROR: no resources found in rack-app1 namespace"})
	})
}

func TestMachineLogsRefused(t *testing.T) {
	testMachine(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("ServiceLogs", "app1", "web", structs.LogsOptions{Prefix: options.Bool(true)}).Return(rawLogs("ERROR: invalid app name\n"), nil)

		res, err := testExecute(e, "logs -a app1 -s web", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"ERROR: invalid app name"})
	})
}

func TestRackLogsRefused(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemLogs", structs.LogsOptions{Prefix: options.Bool(true)}).Return(rawLogs("ERROR: you are unauthorized to access this\n"), nil)

		res, err := testExecute(e, "rack logs", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"ERROR: you are unauthorized to access this"})
	})
}

func TestLogsTrailingError(t *testing.T) {
	stream := "2026-12-05T00:00:00Z service/web/web-1 line1\n2026-12-05T00:00:01Z service/web/web-1 line2\nERROR: container \"web\" in pod \"web-2\" is waiting to start: ContainerCreating\n"
	lines := strings.Split(strings.TrimSuffix(stream, "\n"), "\n")

	cases := []struct {
		name string
		args string
		opts structs.LogsOptions
		code int
	}{
		{"no-follow", " --no-follow", structs.LogsOptions{Follow: options.Bool(false), Prefix: options.Bool(true)}, 1},
		{"follow", "", structs.LogsOptions{Prefix: options.Bool(true)}, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("AppLogs", "app1", tc.opts).Return(rawLogs(stream), nil)

				res, err := testExecute(e, "logs -a app1"+tc.args, nil)
				require.NoError(t, err)
				require.Equal(t, tc.code, res.Code)
				res.RequireStderr(t, []string{""})
				res.RequireStdout(t, lines)
			})
		})
	}
}

func TestRackLogsTrailingErrorNoFollow(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemLogs", structs.LogsOptions{Follow: options.Bool(false), Prefix: options.Bool(true)}).Return(rawLogs("TIME system/aws/component log1\nerror: AccessDeniedException: denied\n\tstatus code: 400, request id: req-1\n"), nil)

		res, err := testExecute(e, "rack logs --no-follow", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"TIME system/aws/component log1", "error: AccessDeniedException: denied", "\tstatus code: 400, request id: req-1"})
	})
}

func TestLogsRefusedAWSError(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppLogs", "app1", structs.LogsOptions{Filter: options.String("a-"), Prefix: options.Bool(true)}).Return(rawLogs("error: InvalidParameterException: Invalid character(s) in term '-'\n\tstatus code: 400, request id: req-1\n"), nil)

		res, err := testExecute(e, "logs -a app1 --filter a-", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"error: InvalidParameterException: Invalid character(s) in term '-'", "\tstatus code: 400, request id: req-1"})
	})
}

func TestLogsRefusedCutNoFollow(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppLogs", "app1", structs.LogsOptions{Follow: options.Bool(false), Prefix: options.Bool(true)}).Return(&cutLogs{Reader: strings.NewReader("ERROR: invalid app name\n"), err: fmt.Errorf("connection reset by peer")}, nil)

		res, err := testExecute(e, "logs -a app1 --no-follow", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"ERROR: invalid app name"})
	})
}

func TestLogsErrorLineMidStreamNoFollow(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppLogs", "app1", structs.LogsOptions{Follow: options.Bool(false), Prefix: options.Bool(true)}).Return(testLogs([]string{"log1", "ERROR: x", "log2"}), nil)

		res, err := testExecute(e, "logs -a app1 --no-follow", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"log1", "ERROR: x", "log2"})
	})
}

func TestLogsEmptyNoFollow(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppLogs", "app1", structs.LogsOptions{Follow: options.Bool(false), Prefix: options.Bool(true)}).Return(rawLogs(""), nil)

		res, err := testExecute(e, "logs -a app1 --no-follow", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{""})
	})
}

func TestLogsEmptyCutNoFollow(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppLogs", "app1", structs.LogsOptions{Follow: options.Bool(false), Prefix: options.Bool(true)}).Return(&cutLogs{Reader: strings.NewReader(""), err: fmt.Errorf("connection reset by peer")}, nil)

		res, err := testExecute(e, "logs -a app1 --no-follow", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: log stream ended before the end of output"})
		res.RequireStdout(t, []string{""})
	})
}

func TestBuildsLogsErrorLineOnly(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("BuildLogs", "app1", "build1", structs.LogsOptions{}).Return(rawLogs("ERROR: invalid build args: x\n"), nil)

		res, err := testExecute(e, "builds logs build1 -a app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"ERROR: invalid build args: x"})
	})
}
