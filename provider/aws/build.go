package aws

import (
	"io"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
)

func (p *Provider) BuildExport(app, id string, w io.Writer) error {
	return p.ExportBuild(p, app, id, w)
}

func (p *Provider) BuildImport(app string, r io.Reader) (*structs.Build, error) {
	return p.ImportBuild(p, app, r)
}

func (p *Provider) BuildLogs(app, id string, opts structs.LogsOptions) (io.ReadCloser, error) {
	b, err := p.BuildGet(app, id)
	if err != nil {
		return nil, err
	}

	opts.Since = nil

	switch b.Status {
	case "running":
		// Delegate to the embedded k8s BuildLogs so a running build's logs
		// stream from the build pod's namespace (the dedicated build namespace
		// under PSA enforce, the app namespace otherwise).
		return p.Provider.BuildLogs(app, id, opts)
	default:
		return k8s.StoredBuildLogs(p, app, b)
	}
}
