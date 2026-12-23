package k8s

import (
	"time"

	"github.com/convox/convox/pkg/manifest"
	ac "k8s.io/api/core/v1"
)

type Engine interface {
	AppIdles(app string) (bool, error)
	AppParameters() map[string]string
	GPUIntanceList(instanceTypes []string) ([]string, error)
	Heartbeat() (map[string]interface{}, error)
	IngressAnnotations(certDuration string) (map[string]string, error)
	IngressClass() string
	IngressInternalClass() string
	Log(app, stream string, ts time.Time, message string) error
	ManifestValidate(m *manifest.Manifest) error
	RegistryAuth(host, username, password string) (string, string, error)
	RepositoryAuth(app string) (string, string, error)
	RepositoryHost(app string) (string, bool, error)
	RepositoryPrefix() string
	ResolverHost() (string, error)
	RepositoryImagesBatchDelete(app string, tags []string) error
	ServiceHost(app string, s manifest.Service) string
	SystemHost() string
	SystemStatus() (string, error)
}

type RegistryPullEngine interface {
	RegistryPullCredentials() (server, username, password string)
}

// PodIdentityEngine syncs a release's cloud roles and returns the creation time of the newest association.
type PodIdentityEngine interface {
	SyncPodIdentity(app string, m *manifest.Manifest) (time.Time, error)
}

// InstanceEngine terminates the cloud instance behind a node.
type InstanceEngine interface {
	TerminateNodeInstance(node *ac.Node) error
}
