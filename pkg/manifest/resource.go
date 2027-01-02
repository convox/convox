package manifest

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	DEFAULT_RESOURCE_ENV_NAME = "URL"

	ResourceProviderAws       = "aws"
	ResourceProviderContainer = "container"
)

var (
	AdditionalEnvNames = []string{
		DEFAULT_RESOURCE_ENV_NAME,
		"USER",
		"PASS",
		"HOST",
		"PORT",
		"NAME",
	}

	RdsNameValidationRegex = regexp.MustCompile("^[a-z]([a-z0-9-]*[a-z0-9])?$")

	resourceObjectNameFilter = regexp.MustCompile(`[^a-z-.]`)
)

type Resource struct {
	Name     string            `yaml:"-"`
	Type     string            `yaml:"type"`
	Provider string            `yaml:"provider,omitempty"`
	Image    string            `yaml:"image,omitempty"`
	Options  map[string]string `yaml:"options"`

	// VersionAsFloat is the version older racks read from an unquoted decimal, set when it differs from the written one.
	VersionAsFloat string `yaml:"-"`
}

type Resources []Resource

// ResourceObjectName returns the resource name as it appears in the names of its Kubernetes objects, without digits.
func ResourceObjectName(name string) string {
	return resourceObjectNameFilter.ReplaceAllString(name, "")
}

// NameConflicts returns the pairs of resources whose different names give the same object name.
func (rs Resources) NameConflicts() [][2]string {
	conflicts := [][2]string{}
	names := map[string]string{}

	for i := range rs {
		key := ResourceObjectName(rs[i].Name)

		name, ok := names[key]
		if !ok {
			names[key] = rs[i].Name
			continue
		}

		if name != rs[i].Name {
			conflicts = append(conflicts, [2]string{name, rs[i].Name})
		}
	}

	return conflicts
}

func (r Resource) DefaultEnv() string {
	return fmt.Sprintf("%s_URL", strings.Replace(strings.ToUpper(r.Name), "-", "_", -1))
}

func (r Resource) LoadEnv() []string {
	envs := []string{}
	for _, e := range AdditionalEnvNames {
		envs = append(envs, r.mountEnv(e))
	}
	return envs
}

func (r Resource) GetName() string {
	return r.Name
}

func (r Resource) mountEnv(envVar string) string {
	return fmt.Sprintf("%s_%s", strings.ReplaceAll(strings.ToUpper(r.Name), "-", "_"), envVar)
}

func (r Resource) IsCustomManagedResource() bool {
	return r.IsRds() || r.IsElastiCache() || r.IsAwsProvider()
}

func (r Resource) IsAwsProvider() bool {
	return r.Provider == ResourceProviderAws
}

func (r Resource) IsRds() bool {
	switch r.Type {
	case "postgres", "mysql", "mariadb":
		return r.IsAwsProvider()
	}
	return strings.HasPrefix(r.Type, "rds-")
}

func (r Resource) RdsNameValidate() error {
	if !RdsNameValidationRegex.MatchString(r.Name) {
		return fmt.Errorf("invalid rds resource name: only alphanumeric letter and hyphen allowed")
	}
	if len(r.Name) > 20 {
		return fmt.Errorf("rds resource name must not exceed 20 char limit")
	}
	return nil
}

func (r Resource) IsElastiCache() bool {
	switch r.Type {
	case "redis", "memcached":
		return r.IsAwsProvider()
	}
	return strings.HasPrefix(r.Type, "elasticache-")
}

func (r Resource) ElastiCacheNameValidate() error {
	if !RdsNameValidationRegex.MatchString(r.Name) {
		return fmt.Errorf("invalid elasticache resource name: only alphanumeric letter and hyphen allowed")
	}
	if len(r.Name) > 20 {
		return fmt.Errorf("elasticache resource name must not exceed 20 char limit")
	}
	return nil
}

// unsupportedOptions returns the options that make the rack refuse an ElastiCache memcached resource at promote.
func (r *Resource) unsupportedOptions() []string {
	if !r.IsElastiCache() || strings.TrimPrefix(r.Type, "elasticache-") != "memcached" {
		return nil
	}

	names := []string{}

	for k := range r.Options {
		switch strings.ToLower(k) {
		// an import reads no other option, and engine can turn the resource into redis
		case "import", "engine":
			return nil
		case "applyimmediately", "atrestencryptionenabled", "authtoken", "automaticfailoverenabled",
			"numcacheclusters", "replicationgroupdescription", "replicationgroupid", "transitencryptionmode":
			names = append(names, k)
			continue
		}

		// the rack ignores these three in any other case
		switch k {
		case "durable", "encrypted", "password":
			names = append(names, k)
		}
	}

	slices.Sort(names)

	return names
}

func (r Resource) IsContainerizedResource() bool {
	switch r.Type {
	case "postgres", "mysql", "mariadb", "redis", "memcached", "postgis":
		return r.Provider == "" || r.Provider == ResourceProviderContainer
	default:
		return false
	}
}
