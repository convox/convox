package k8s

import (
	"github.com/convox/convox/pkg/structs"
	"github.com/pkg/errors"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
)

const buildProcessRefusal = "exec and file copy are not available on build processes"

func (p *Provider) buildProcess(app, pid string) (bool, error) {
	pd, err := p.GetPodFromInformer(pid, p.AppNamespace(app))
	if k8serrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, errors.WithStack(err)
	}

	if pd.Labels["service-type"] != "build" {
		return false, nil
	}

	// service pods can carry any service-type from convox.yml; their type cannot be set there
	return pd.Labels["type"] == "process" || pd.Labels["type"] == "build-helper", nil
}

func (p *Provider) refuseBuildProcess(app, pid string) error {
	build, err := p.buildProcess(app, pid)
	if err != nil {
		return err
	}

	if build {
		return errors.WithStack(structs.ErrBadRequest(buildProcessRefusal))
	}

	return nil
}

func (p *Provider) execTarget(app, pid string, candidates structs.Processes) (string, error) {
	build, err := p.buildProcess(app, pid)
	if err != nil {
		return "", err
	}

	if !build {
		return pid, nil
	}

	for i := range candidates {
		build, err := p.buildProcess(app, candidates[i].Id)
		if err != nil {
			return "", err
		}

		if !build {
			return candidates[i].Id, nil
		}
	}

	return "", errors.WithStack(structs.ErrBadRequest(buildProcessRefusal))
}
