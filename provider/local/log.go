package local

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/logstorage"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
)

var logs = logstorage.New()

func (p *Provider) Log(app, stream string, ts time.Time, message string) error {
	logs.Append(app, ts, stream, message)
	logs.Append(fmt.Sprintf("%s/%s", app, stream), ts, stream, message)

	return nil
}

func (p *Provider) AppLogs(name string, opts structs.LogsOptions) (io.ReadCloser, error) {
	r, w := io.Pipe()

	go subscribeLogs(p.Context(), w, name, opts)

	return r, nil
}

func (p *Provider) BuildLogs(app, id string, opts structs.LogsOptions) (io.ReadCloser, error) {
	b, err := p.BuildGet(app, id)
	if err != nil {
		return nil, err
	}

	switch b.Status {
	case "running":
		return p.ProcessLogs(app, b.Process, opts)
	default:
		u, err := url.Parse(b.Logs)
		if err != nil {
			return nil, err
		}

		switch u.Scheme {
		case "object":
			return p.ObjectFetch(u.Hostname(), u.Path)
		default:
			return nil, k8s.BuildLogsMissing(b)
		}
	}
}

func (p *Provider) ProcessLogs(app, pid string, opts structs.LogsOptions) (io.ReadCloser, error) {
	ps, err := p.ProcessGet(app, pid)
	if err != nil {
		return nil, err
	}

	stream := fmt.Sprintf("%s/service/%s/%s", app, ps.Name, pid)

	r, w := io.Pipe()

	ctx, cancel := context.WithCancel(p.Context())

	go subscribeLogs(ctx, w, stream, opts)
	go p.watchForProcessTermination(ctx, app, pid, cancel)

	return r, nil
}

func (p *Provider) SystemLogs(opts structs.LogsOptions) (io.ReadCloser, error) {
	r, w := io.Pipe()

	go subscribeLogs(p.Context(), w, "system", opts)

	return r, nil
}

func subscribeLogs(ctx context.Context, w io.WriteCloser, stream string, opts structs.LogsOptions) {
	defer w.Close()

	ch := make(chan logstorage.Log, 1000)

	sctx, cancel := context.WithCancel(ctx)
	defer cancel()

	since := time.Now().UTC().Add(-1 * common.DefaultDuration(opts.Since, 0))
	follow := common.DefaultBool(opts.Follow, true)

	logs.Subscribe(sctx, ch, stream, since, follow)

	for {
		select {
		case <-ctx.Done():
			return
		case l, ok := <-ch:
			if !ok {
				return
			}
			if opts.Filter != nil && !strings.Contains(l.Message, *opts.Filter) {
				continue
			}
			prefix := ""
			if common.DefaultBool(opts.Prefix, false) {
				prefix = fmt.Sprintf("%s %s ", l.Timestamp.Format(time.RFC3339), l.Prefix)
			}
			if _, err := fmt.Fprintf(w, "%s%s\n", prefix, l.Message); err != nil {
				return
			}
		}
	}
}
