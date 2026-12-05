package cli

import (
	"fmt"
	"io"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/sdk"
	"github.com/convox/stdcli"
)

func init() {
	register("logs", "get logs for an app", Logs, stdcli.CommandOptions{
		Flags: append(stdcli.OptionFlags(structs.LogsOptions{}), flagApp, flagNoFollow, flagRack,
			stdcli.StringFlag("service", "s", "service name"),
		),
		Validate: stdcli.Args(0),
	}, WithCloud())
}

func Logs(rack sdk.Interface, c *stdcli.Context) error {
	var opts structs.LogsOptions

	if err := c.Options(&opts); err != nil {
		return err
	}

	if c.Bool("no-follow") {
		opts.Follow = options.Bool(false)
	}

	opts.Prefix = options.Bool(true)

	if rack.ClientType() != "standard" && c.String("service") == "" {
		return fmt.Errorf("logs must specify --service")
	}

	var r io.ReadCloser
	var err error
	if c.String("service") != "" {
		r, err = rack.ServiceLogs(app(c), c.String("service"), opts)
		if err != nil {
			return err
		}
	} else {
		r, err = rack.AppLogs(app(c), opts)
		if err != nil {
			return err
		}
	}

	return copyLogStream(c, r)
}

func copyLogStream(c *stdcli.Context, r io.Reader) error {
	t := &logTail{w: c}

	if _, err := io.Copy(t, r); err == nil {
		if t.failed() && (t.lines == 1 || c.Bool("no-follow")) {
			return stdcli.Exit(1)
		}

		if c.Bool("no-follow") {
			return logStreamErr(r)
		}
	}

	return nil
}

type logTail struct {
	w     io.Writer
	head  []byte
	lines int
	mid   bool
	cont  bool
}

func (t *logTail) Write(p []byte) (int, error) {
	for _, b := range p {
		switch {
		case b == '\n':
			t.mid = false
		case !t.mid && b == '\t':
			// aws-sdk-go errors continue on a tab-indented "status code" line
			t.mid, t.cont = true, true
		case !t.mid:
			t.mid, t.cont = true, false
			t.lines++
			t.head = append(t.head[:0], b)
		case !t.cont && len(t.head) < len("error: "):
			t.head = append(t.head, b)
		}
	}

	return t.w.Write(p)
}

func (t *logTail) failed() bool {
	return string(t.head) == "ERROR: " || string(t.head) == "error: "
}

func logStreamErr(r io.Reader) error {
	if s, ok := r.(interface{ Err() error }); ok && s.Err() != nil {
		return fmt.Errorf("log stream ended before the end of output")
	}

	return nil
}
