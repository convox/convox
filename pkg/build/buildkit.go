package build

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/kballard/go-shellquote"
	"github.com/pkg/errors"
)

type BuildKit struct {
	policy []string
}

func (bk *BuildKit) Build(bb *Build, dir string) error {
	config := filepath.Join(dir, bb.Manifest)

	if _, err := os.Stat(config); os.IsNotExist(err) {
		return fmt.Errorf("no such file: %s", bb.Manifest)
	}

	data, err := os.ReadFile(config)
	if err != nil {
		return err
	}

	env, err := common.AppEnvironment(bb.Provider, bb.App)
	if err != nil {
		return err
	}

	benv, err := bb.buildEnvs()
	if err != nil {
		return err
	}

	for k, v := range benv {
		env[k] = v
	}

	m, err := manifest.Load(data, env)
	if err != nil {
		return err
	}

	if err := m.Validate(); err != nil {
		return err
	}

	bb.warnResourceNames(m)

	if os.Getenv("CONVOX_TID") != "" {
		if err := m.ValidateTenantIngressAnnotations(); err != nil {
			return err
		}
	}

	type build struct {
		Build manifest.ServiceBuild
		Image string
		Tag   string
	}

	var builds []build

	for i := range m.Services {
		b := build{
			Build: m.Services[i].Build,
			Image: m.Services[i].Image,
		}

		if bb.Push != "" {
			b.Tag = fmt.Sprintf("%s:%s.%s", bb.Push, m.Services[i].Name, bb.Id)
		}

		builds = append(builds, b)
	}

	prev := ""
	if os.Getenv("ECR_IMMUTABLE_TAGS_ENABLED") == "true" && bk.imageManifestCacheProvider(os.Getenv("PROVIDER")) {
		prev = bk.previousBuild(bb)
	}

	bk.policy = nil

	if os.Getenv("BUILD_REGISTRY_SCOPE") == "app" && bb.Push != "" {
		file, err := writeSourcePolicy(bb.Push)
		if err != nil {
			return err
		}
		defer os.Remove(file)

		bk.policy = []string{"--source-policy-file", file}
	}

	h := newHelper(bk, bb)
	if h != nil {
		defer os.RemoveAll(h.dir)
	}

	for ix, build := range builds {
		if build.Image != "" {
			os.WriteFile(fmt.Sprintf("%s/Dockerfile.%d", dir, ix), []byte(fmt.Sprintf("FROM %s", build.Image)), 0600)

			if err := bk.build(bb, dir, fmt.Sprintf("Dockerfile.%d", ix), build.Tag, prev, env); err != nil {
				return err
			}
		} else {
			path := filepath.Join(dir, build.Build.Path)
			if rel, err := filepath.Rel(dir, path); err != nil || !filepath.IsLocal(rel) {
				return fmt.Errorf("build path is outside the source: %s", build.Build.Path)
			}
			run := bk.build
			if h != nil && !hasOnbuild(filepath.Join(path, build.Build.Manifest)) {
				run = h.build
			}
			if err := run(bb, path, build.Build.Manifest, build.Tag, prev, env); err != nil {
				return err
			}
		}
	}

	return nil
}

func (*BuildKit) Login(bb *Build) error {
	var registries map[string]struct {
		Username string
		Password string
	}

	type auth struct {
		Auth string `json:"auth"`
	}

	type authConfig struct {
		Auths map[string]auth
	}

	if err := json.Unmarshal([]byte(bb.Auth), &registries); err != nil {
		return err
	}

	ac := authConfig{Auths: make(map[string]auth)}
	for host, entry := range registries {
		ac.Auths[host] = auth{
			Auth: base64.StdEncoding.EncodeToString([]byte(fmt.Sprintf("%s:%s", entry.Username, entry.Password))),
		}
	}

	f, err := json.Marshal(ac)
	if err != nil {
		return err
	}

	err = os.WriteFile(fmt.Sprintf("%s/.docker/config.json", os.Getenv("HOME")), f, 0600)
	if err != nil {
		return errors.WithStack(fmt.Errorf("failed to create registry credentials file - %s", err.Error()))
	}

	return nil
}

func (*BuildKit) cacheProvider(provider string) bool {
	return provider == "azure" || provider == "do" || provider == "gcp"
}

func (*BuildKit) imageManifestCacheProvider(provider string) bool {
	if disable, err := strconv.ParseBool(os.Getenv("DISABLE_IMAGE_MANIFEST_CACHE")); err != nil || disable {
		// until this release: https://github.com/moby/buildkit/pull/4336
		return false
	}
	return provider != "" && strings.Contains("aws", provider) // skipcq
}

func (*BuildKit) previousBuild(bb *Build) string {
	bs, err := bb.Provider.BuildList(bb.App, structs.BuildListOptions{Limit: options.Int(50)})
	if err != nil {
		return ""
	}

	for i := range bs {
		if bs[i].Status == "complete" {
			return bs[i].Id
		}
	}

	return ""
}

func (*BuildKit) cacheImportRef(bb *Build, reg, prev string) string {
	refs := []string{reg}
	if prev != "" {
		refs = []string{fmt.Sprintf("%s.%s", reg, prev), reg}
	}

	for _, ref := range refs {
		if _, err := bb.Exec.Execute("skopeo", "--command-timeout", "30s", "inspect", "--raw", fmt.Sprintf("docker://%s", ref)); err == nil {
			return ref
		}
	}

	return ""
}

func (*BuildKit) buildArgs(development bool, dockerfile string, env map[string]string) ([]string, error) {
	fd, err := os.Open(dockerfile)
	if err != nil {
		return nil, err
	}
	defer fd.Close() // skipcq

	s := bufio.NewScanner(fd)

	var args []string

	for s.Scan() {
		fields := strings.Fields(strings.TrimSpace(s.Text()))

		if len(fields) < 2 {
			continue
		}

		parts := strings.Split(fields[1], "=")

		switch fields[0] {
		case "FROM":
			if development && strings.Contains(strings.ToLower(s.Text()), "as development") {
				args = append(args, "--opt", "target=development")
			}
		case "ARG":
			k := strings.TrimSpace(parts[0])
			if v, ok := env[k]; ok {
				args = append(args, "--opt", fmt.Sprintf("build-arg:%s=%s", k, v))
			}
		}
	}

	return args, nil
}

func (*BuildKit) entrypoint(bb *Build, tag string) []string {
	data, err := bb.Exec.Execute("skopeo", "inspect", "--config", fmt.Sprintf("docker://%s", tag))
	if err != nil {
		fmt.Fprint(bb.writer, "failed to retrieve image entrypoint", "-", err.Error())
		return nil
	}

	inspect := struct {
		Config struct {
			Entrypoint []string
		}
	}{}

	err = json.Unmarshal(data, &inspect)
	if err != nil {
		fmt.Fprint(bb.writer, "failed to retrieve image entrypoint", "-", err.Error())
		return nil
	}

	return inspect.Config.Entrypoint
}

// skipcq
func (bk *BuildKit) build(bb *Build, path, dockerfile, tag, prev string, env map[string]string) error {
	if path == "" {
		return fmt.Errorf("must have path to build")
	}

	args := []string{"build"}
	args = append(args,
		"--frontend", "dockerfile.v0",
		"--local", fmt.Sprintf("context=%s", path),
		"--local", fmt.Sprintf("dockerfile=%s", path),
		"--opt", fmt.Sprintf("filename=%s", dockerfile),
	) // skipcq
	outputOpt := fmt.Sprintf("type=image,name=%s,push=true", tag)
	if os.Getenv("PROVIDER") == "local" {
		outputOpt = fmt.Sprintf("type=image,name=%s,push=true,registry.insecure=true", tag)
	}
	args = append(args, "--output", outputOpt) // skipcq

	archs := common.BuildArchs(os.Getenv("BUILD_ARCHS"))
	platformed := len(archs) > 0 && (!bb.Development || len(archs) == 1)

	if platformed {
		platforms := make([]string, len(archs))
		for i, a := range archs {
			platforms[i] = "linux/" + a
		}
		args = append(args, "--opt", fmt.Sprintf("platform=%s", strings.Join(platforms, ","))) // skipcq
	}

	args = append(args, bk.policy...)
	args = append(args, bk.cacheArgs(bb, tag, prev, "", true)...)

	df := filepath.Join(path, dockerfile)

	ba, err := bk.buildArgs(bb.Development, df, env)
	if err != nil {
		return err
	}

	args = append(args, ba...)

	if !bb.Cache {
		args = append(args, "--no-cache")
	}

	if bb.Terminal {
		if err := bb.Exec.Terminal("buildctl", args...); err != nil {
			return err
		}
	} else {
		if err := bb.Exec.Run(bb.writer, "buildctl", args...); err != nil {
			err = bk.policyError(bb, err)
			if platformed {
				return platformError(bb, archs, err)
			}
			return err
		}
	}

	return bk.recordEntrypoint(bb, tag)
}

func platformError(bb *Build, archs []string, err error) error {
	if !strings.Contains(bb.logs.String(), "no match for platform") {
		return err
	}
	if len(archs) == 1 {
		return fmt.Errorf("an image in this build is not published for the requested build architecture (%s): use an image published for %s or a multi-arch image", archs[0], archs[0])
	}
	return fmt.Errorf("an image in this build is not published for the requested build architectures (%s): set the BuildArch app parameter to an architecture the image supports (convox apps params set BuildArch=amd64 -a %s) or use multi-arch images", strings.Join(archs, ","), bb.App)
}

// cacheArgs returns one invocation's cache flags; local is false when it must not use this pod's cache directory.
func (bk *BuildKit) cacheArgs(bb *Build, tag, prev, suffix string, local bool) []string {
	var args []string

	localCacheAdded := false

	if local && os.Getenv("BUILDKIT_HOST_PATH_CACHE_ENABLE") == "true" {
		args = append(args,
			"--import-cache", "type=local,src=/var/lib/buildkit",
			"--export-cache", "type=local,dest=/var/lib/buildkit",
		) // skipcq
		localCacheAdded = true
	}

	tagParts := strings.Split(tag, ":")
	reg := tagParts[0]
	if len(tagParts) > 1 && strings.LastIndex(tagParts[1], ".") > 0 {
		// remove service build id(...<service>.<build-id>) and put buildcache
		reg = fmt.Sprintf("%s.buildcache", tag[:strings.LastIndex(tag, ".")])
	} else {
		reg = fmt.Sprintf("%s:buildcache", reg)
	}
	reg += suffix

	if bk.cacheProvider(os.Getenv("PROVIDER")) {
		args = append(args,
			"--export-cache", fmt.Sprintf("mode=max,image-manifest=true,oci-mediatypes=true,ignore-error=true,type=registry,ref=%s", reg),
			"--import-cache", fmt.Sprintf("type=registry,ref=%s", reg),
		) // skipcq
	} else if bk.imageManifestCacheProvider(os.Getenv("PROVIDER")) {
		export, imp := reg, reg
		if os.Getenv("ECR_IMMUTABLE_TAGS_ENABLED") == "true" {
			export, imp = fmt.Sprintf("%s.%s", reg, bb.Id), bk.cacheImportRef(bb, reg, prev)
		}
		args = append(args, "--export-cache", fmt.Sprintf("mode=max,image-manifest=true,oci-mediatypes=true,ignore-error=true,compression=estargz,type=registry,ref=%s", export)) // skipcq
		if imp != "" {
			args = append(args, "--import-cache", fmt.Sprintf("type=registry,ignore-error=true,ref=%s", imp)) // skipcq
		}
	} else if local && !localCacheAdded {
		// keep a local cache for services using the same Dockerfile
		args = append(args,
			"--export-cache", "type=local,dest=/var/lib/buildkit",
			"--import-cache", "type=local,src=/var/lib/buildkit",
		) // skipcq
	}

	return args
}

func (bk *BuildKit) recordEntrypoint(bb *Build, tag string) error {
	ep := bk.entrypoint(bb, tag)
	if len(ep) > 0 {
		opts := structs.BuildUpdateOptions{
			Entrypoint: options.String(shellquote.Join(ep...)),
		}

		if _, err := bb.Provider.BuildUpdate(bb.App, bb.Id, opts); err != nil {
			return err
		}
	}

	return nil
}
