package k8s

import (
	"fmt"
	"path"
	"strings"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/structs"
	"github.com/pkg/errors"
)

// Console builds sandbox snapshots in one app and starts them in the other.
const (
	sandboxApp         = "convox-sandboxes"
	sandboxSnapshotApp = "convox-snapshots"
)

type appImage struct {
	source string
	image  string
}

// manifestPodImages lists the images that a release takes from the manifest without a build.
func manifestPodImages(m *manifest.Manifest) []appImage {
	images := []appImage{}

	for i := range m.Services {
		if c := m.Services[i].InitContainer; c != nil {
			images = append(images, appImage{fmt.Sprintf("service %s: initContainer", m.Services[i].Name), c.Image})
		}
	}

	for _, r := range m.Resources {
		if !r.IsCustomManagedResource() {
			images = append(images, appImage{"resource " + r.Name, r.Image})
		}
	}

	return images
}

func (p *Provider) validateAppImages(app string, images []appImage) error {
	if p.BuildRegistryScope != "app" {
		return nil
	}

	repo, _, err := p.Engine.RepositoryHost(app)
	if err != nil {
		return errors.WithStack(err)
	}

	messages := []string{}

	for _, i := range images {
		if common.OtherAppImage(i.image, repo) {
			messages = append(messages, fmt.Sprintf("%s: image %s belongs to another app, which is not allowed while build_registry_scope=app", i.source, i.image))
		}
	}

	if len(messages) > 0 {
		return structs.ErrBadRequest("%s", strings.Join(messages, "\n"))
	}

	return nil
}

func (p *Provider) validateRunImage(app, service, image string) error {
	if p.BuildRegistryScope == "app" && app == sandboxApp {
		repo, _, err := p.Engine.RepositoryHost(app)
		if err != nil {
			return errors.WithStack(err)
		}

		if !common.OtherAppImage(image, path.Join(path.Dir(repo), sandboxSnapshotApp)) {
			return nil
		}
	}

	return p.validateAppImages(app, []appImage{{"service " + service, image}})
}
