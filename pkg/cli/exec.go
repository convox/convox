package cli

import (
	"errors"
	"io"
	"os"
	"strings"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/sdk"
	"github.com/convox/stdcli"
)

func init() {
	register("exec", "execute a command in a running process", Exec, stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack, flagApp},
		Usage:    "<pid> <command>",
		Validate: stdcli.ArgsMin(2),
	}, WithCloud())
}

func Exec(rack sdk.Interface, c *stdcli.Context) error {
	pid := c.Arg(0)
	command := strings.Join(c.Args[1:], " ")

	opts := structs.ProcessExecOptions{}

	if w, h, err := c.TerminalSize(); err == nil {
		opts.Height = options.Int(h)
		opts.Width = options.Int(w)
	}

	if !stdcli.IsTerminal(os.Stdin) {
		opts.Tty = options.Bool(false)
	}

	restore := c.TerminalRaw()
	defer restore()

	out := &logTail{w: c}

	code, err := rack.ProcessExec(app(c), pid, command, struct {
		io.Reader
		io.Writer
	}{c, out}, opts)
	if err != nil {
		// A refusal from the rack is the only output, and no command ran.
		if errors.Is(err, sdk.ErrExecIncomplete) && out.failed() && out.lines == 1 {
			return stdcli.Exit(1)
		}
		return execExitError(rack, err, "The command may still be running in the target process, so retrying could run it twice.")
	}

	return stdcli.Exit(code)
}
