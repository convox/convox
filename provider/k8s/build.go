package k8s

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	ca "github.com/convox/convox/provider/k8s/pkg/apis/convox/v1"
	shellquote "github.com/kballard/go-shellquote"
	"github.com/pkg/errors"
	ac "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func (p *Provider) buildImage(provider string) string {
	img := fmt.Sprintf("%s-build", p.Image)
	if p.buildPrivileged(provider) {
		img = fmt.Sprintf("%s-build-privileged", p.Image)
	}
	return img
}

func (*Provider) buildPrivileged(provider string) bool {
	return strings.Contains("do gcp aws azure local", provider) // skipcq
}

var buildCredentialEnv = map[string]bool{"BUILD_AUTH": true, "RACK_URL": true}

// escapeVarRefs keeps Kubernetes from expanding $(VAR) in a build pod arg or env value: every
// reference on a tid rack, references to the build's credentials on any other.
func (p *Provider) escapeVarRefs(s string) string {
	if p.FeatureGates[options.FeatureGateTid] {
		return strings.ReplaceAll(s, "$", "$$")
	}

	var b strings.Builder

	for i := 0; i < len(s); i++ {
		if s[i] != '$' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}

		n := 1

		if rest := s[i+1:]; rest[0] == '(' {
			end := strings.IndexByte(rest, ')')
			if end < 0 {
				b.WriteString(s[i:])
				break
			}

			n = end + 1

			if buildCredentialEnv[rest[1:end]] {
				b.WriteByte('$')
			}
		}

		b.WriteString(s[i : i+1+n])
		i += n
	}

	return b.String()
}

// escapeBuildCommand applies escapeVarRefs to the build command as the pod receives it, word by word.
func (p *Provider) escapeBuildCommand(cmd string) (string, error) {
	if p.FeatureGates[options.FeatureGateTid] {
		return p.escapeVarRefs(cmd), nil
	}

	words, err := shellquote.Split(cmd)
	if err != nil {
		return "", err
	}

	for i := range words {
		words[i] = p.escapeVarRefs(words[i])
	}

	return shellquote.Join(words...), nil
}

func (p *Provider) BuildCancel(app, id string) error {
	b, err := p.BuildGet(app, id)
	if k8serrors.IsNotFound(err) {
		return errors.WithStack(structs.ErrNotFound("no such build: %s", id))
	}
	if err != nil {
		return errors.WithStack(err)
	}

	if b.Status != "running" || b.Process == "" {
		return errors.WithStack(structs.ErrBadRequest("build %s is not running", b.Id))
	}

	pd, ns, err := p.buildPod(app, b.Process)
	if err != nil {
		return errors.WithStack(err)
	}

	if pd != nil {
		uid := pd.UID
		err := p.Cluster.CoreV1().Pods(ns).Delete(context.TODO(), pd.Name, am.DeleteOptions{
			Preconditions: &am.Preconditions{UID: &uid},
		})
		if err != nil && !k8serrors.IsNotFound(err) && !k8serrors.IsConflict(err) {
			return errors.WithStack(err)
		}
	}

	// Re-read now the builder is gone, so a build that finished during the
	// call keeps its own outcome.
	kb, err := p.Convox.ConvoxV1().Builds(p.AppNamespace(app)).Get(strings.ToLower(id), am.GetOptions{})
	if err != nil {
		return errors.WithStack(err)
	}

	if kb.Spec.Status != "running" {
		return nil
	}

	kb.Spec.Ended = time.Now().UTC().Format(common.SortableTime)
	kb.Spec.Reason = fmt.Sprintf("cancelled by %s", p.ContextActor())
	kb.Spec.Status = "failed"

	if _, err := p.Convox.ConvoxV1().Builds(p.AppNamespace(app)).Update(kb); err != nil {
		if k8serrors.IsConflict(err) {
			return errors.WithStack(structs.ErrConflict("build %s is being modified, try again", b.Id))
		}
		return errors.WithStack(err)
	}

	_ = p.EventSend("build:cancel", structs.EventSendOptions{Data: map[string]string{"app": app, "id": b.Id}})

	return nil
}

func (p *Provider) BuildCreate(app, url string, opts structs.BuildCreateOptions) (*structs.Build, error) {
	appObj, err := p.appGetLive(app)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	manifestPath := common.CoalesceString(common.DefaultString(opts.Manifest, ""), "convox.yml")

	if !common.DefaultBool(opts.External, false) {
		if _, ok := appObjectKey(app, url); !ok {
			return nil, structs.ErrBadRequest("invalid build source: %s", url)
		}
		if !filepath.IsLocal(strings.TrimLeft(manifestPath, "/")) {
			return nil, structs.ErrBadRequest("invalid manifest: %s", manifestPath)
		}
	}

	b := structs.NewBuild(app)

	b.Description = common.DefaultString(opts.Description, "")
	b.GitSha = common.DefaultString(opts.GitSha, "")
	b.Started = time.Now()

	if _, err := p.buildCreate(b); err != nil {
		return nil, errors.WithStack(err)
	}

	if common.DefaultBool(opts.External, false) {
		b, err := p.BuildGet(app, b.Id)
		if err != nil {
			return nil, err
		}

		// The api adds a registry token to this URL, which is not tenant-scoped. Image
		// import never reads it, so withhold it rather than refusing the build.
		if !p.FeatureGates[options.FeatureGateTid] {
			b.Repository = fmt.Sprintf("https://api.%s/%s%s", p.Domain, p.Engine.RepositoryPrefix(), app)
		}

		return b, nil
	}

	auth, err := p.buildAuth(b)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	cache := !common.DefaultBool(opts.NoCache, false)

	env := map[string]string{
		"BUILD_APP":                       app,
		"BUILD_AUTH":                      string(auth),
		"BUILD_DEVELOPMENT":               fmt.Sprintf("%t", common.DefaultBool(opts.Development, false)),
		"BUILD_GENERATION":                "2",
		"BUILD_ID":                        b.Id,
		"BUILD_MANIFEST":                  manifestPath,
		"BUILD_RACK":                      p.Name,
		"BUILD_URL":                       url,
		"BUILD_GIT_SHA":                   b.GitSha,
		"BUILDKIT_ENABLED":                p.BuildkitEnabled,
		"PROVIDER":                        os.Getenv("PROVIDER"),
		"DISABLE_IMAGE_MANIFEST_CACHE":    os.Getenv("DISABLE_IMAGE_MANIFEST_CACHE"),
		"ECR_IMMUTABLE_TAGS_ENABLED":      os.Getenv("ECR_IMMUTABLE_TAGS_ENABLED"),
		"BUILDKIT_HOST_PATH_CACHE_ENABLE": os.Getenv("BUILDKIT_HOST_PATH_CACHE_ENABLE"),
		"BUILD_ARCHS":                     os.Getenv("BUILD_ARCHS"),
		"RACK_URL":                        fmt.Sprintf("https://convox:%s@api.%s.svc.cluster.local:5443", p.Password, p.Namespace),
		"CONVOX_TID":                      p.ContextTID(),
		// Propagate audit actor so build pod callbacks don't use the rack password as actor.
		"CONVOX_ACTOR": p.ContextActor(),
	}

	repo, _, err := p.Engine.RepositoryHost(app)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	env["BUILD_PUSH"] = repo

	if p.BuildRegistryScope == "app" {
		env["BUILD_REGISTRY_SCOPE"] = "app"
	}

	buildCmd := fmt.Sprintf("build -method tgz -cache %t", cache)
	if opts.BuildArgs != nil {
		for _, v := range *opts.BuildArgs {
			if len(strings.SplitN(v, "=", 2)) > 2 {
				return nil, structs.ErrBadRequest("invalid build args:%s", v)
			}
			buildCmd = fmt.Sprintf("%s -build-args %s", buildCmd, v)
		}
	}

	buildCmd, err = p.escapeBuildCommand(buildCmd)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	psOpts := structs.ProcessRunOptions{
		Command:     options.String(buildCmd),
		Environment: env,
		IsBuild:     true,
	}

	if nlbs := appObj.Parameters[structs.AppParamBuildLabels]; nlbs != "" {
		psOpts.NodeLabels = options.String(nlbs)
	}

	if arch := appObj.Parameters[structs.AppParamBuildArch]; arch != "" {
		if arch != "amd64" && arch != "arm64" {
			return nil, fmt.Errorf("invalid BuildArch: %s, must be amd64 or arm64", arch)
		}
		psOpts.BuildArch = options.String(arch)
		env["BUILD_ARCHS"] = arch
	}

	var helper *buildHelper

	if home := p.buildNativeArch(); home != "" && psOpts.BuildArch == nil && psOpts.NodeLabels == nil {
		switch archs := common.BuildArchs(env["BUILD_ARCHS"]); len(archs) {
		case 1:
			psOpts.BuildArch = options.String(archs[0])
		case 2:
			psOpts.BuildArch = options.String(home)

			if !common.DefaultBool(opts.Development, false) {
				other := archs[0]
				if other == home {
					other = archs[1]
				}

				h, err := p.buildHelperPrepare(app, b.Id, other)
				if err != nil {
					return nil, errors.WithStack(err)
				}

				for k, v := range h.env() {
					env[k] = v
				}

				helper = h
			}
		}
	}

	if cpu := appObj.Parameters[structs.AppParamBuildCpu]; cpu != "" {
		v, err := strconv.ParseInt(cpu, 10, 32)
		if err != nil {
			return nil, structs.ErrBadRequest("invalid build cpu: %s, err: %s", cpu, err)
		}
		psOpts.Cpu = options.Int(int(v))
	}

	if mem := appObj.Parameters[structs.AppParamBuildMem]; mem != "" {
		v, err := strconv.ParseInt(mem, 10, 32)
		if err != nil {
			return nil, structs.ErrBadRequest("invalid build mem: %s, err: %s", mem, err)
		}
		psOpts.Memory = options.Int(int(v))
	}

	if p.BuildkitEnabled == "true" {
		psOpts.Image = options.String(p.buildImage(os.Getenv("PROVIDER")))
		psOpts.Privileged = options.Bool(p.buildPrivileged(os.Getenv("PROVIDER")))
	} else {
		psOpts.Image = options.String(p.Image)
		psOpts.Volumes = map[string]string{
			p.Socket: "/var/run/docker.sock",
		}
	}

	for k, v := range env {
		env[k] = p.escapeVarRefs(v)
	}

	ps, err := p.ProcessRun(app, "build", psOpts)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	b, err = p.BuildGet(app, b.Id)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	b.Process = ps.Id
	b.Status = "running"

	if _, err := p.buildUpdate(b); err != nil {
		return nil, errors.WithStack(err)
	}

	// The build falls back to emulation when its helper never answers.
	if helper != nil {
		// p.ctx is the request context and ends when this handler returns.
		hp := *p
		hp.ctx = context.WithoutCancel(p.ctx)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					fmt.Printf("panic in buildHelperStart for build %s: %v\nstack: %s\n", b.Id, r, debug.Stack())
				}
			}()

			if err := hp.buildHelperStart(app, ps.Id, helper, &psOpts); err != nil {
				_ = hp.logger.Errorf("build %s: %s helper: %s", b.Id, helper.arch, err)
			}
		}()
	}

	return b, nil
}

func (p *Provider) BuildExport(app, id string, w io.Writer) error {
	return p.ExportBuild(p, app, id, w)
}

// ExportBuild writes the build's images and its logs, which are read from s.
func (p *Provider) ExportBuild(s ObjectStorage, app, id string, w io.Writer) error {
	build, err := p.BuildGet(app, id)
	if err != nil {
		return errors.WithStack(err)
	}

	var services []string

	r, err := p.ReleaseGet(app, build.Release)
	if err != nil {
		return errors.WithStack(err)
	}

	env := structs.Environment{}

	if err := env.Load([]byte(r.Env)); err != nil {
		return errors.WithStack(err)
	}

	m, err := manifest.Load([]byte(build.Manifest), env)
	if err != nil {
		return errors.WithStack(err)
	}

	for i := range m.Services {
		services = append(services, m.Services[i].Name)
	}

	if len(services) < 1 {
		return errors.WithStack(structs.ErrBadRequest("no services found to export"))
	}

	bjson, err := json.MarshalIndent(build, "", "  ")
	if err != nil {
		return errors.WithStack(err)
	}

	tmp, err := os.MkdirTemp(os.TempDir(), "")
	if err != nil {
		return errors.WithStack(err)
	}

	defer os.RemoveAll(tmp)

	repo, _, err := p.Engine.RepositoryHost(app)
	if err != nil {
		return errors.WithStack(err)
	}

	user, pass, err := p.Engine.RepositoryAuth(app)
	if err != nil {
		return errors.WithStack(err)
	}

	if err := exportBuildLogs(s, app, build, filepath.Join(tmp, buildLogsFile)); err != nil {
		fmt.Printf("err: export logs of build %s: %+v\n", id, err)
	}

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	started := false

	start := func() error {
		started = true

		if rw, ok := w.(http.ResponseWriter); ok {
			rw.WriteHeader(http.StatusOK)
		}

		dataHeader := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     "build.json",
			Mode:     0600,
			Size:     int64(len(bjson)),
		}

		if err := tw.WriteHeader(dataHeader); err != nil {
			return errors.WithStack(err)
		}

		_, err := tw.Write(bjson)
		return errors.WithStack(err)
	}

	beat := func() error {
		if !started {
			if err := start(); err != nil {
				return err
			}
		}

		if err := gz.Flush(); err != nil {
			return errors.WithStack(err)
		}

		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}

		return nil
	}

	err = withKeepalive(p.Context(), beat, func(ctx context.Context) error {
		for _, service := range services {
			from := fmt.Sprintf("docker://%s:%s.%s", repo, service, build.Id)
			to := fmt.Sprintf("oci-archive:%s/%s.%s.tar", tmp, service, build.Id)

			if out, err := p.skopeo(ctx, repo, "--tmpdir", tmp, "copy", "--all", "--src-creds", fmt.Sprintf("%s:%s", user, pass), from, to); err != nil {
				return errors.Errorf("failed to export image for service %s - %s\n%s", service, err, out)
			}
		}

		return nil
	})
	if err != nil {
		return errors.WithStack(err)
	}

	if !started {
		if err := start(); err != nil {
			return err
		}
	}

	err = filepath.Walk(tmp, func(file string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		header, err := tar.FileInfoHeader(fi, file)
		if err != nil {
			return err
		}

		// strip tmp dir preffix
		ff := strings.Split(file, "/")
		fname := strings.Join(ff[3:], "/")

		header.Name = fname

		if err := tw.WriteHeader(header); err != nil {
			return err
		}

		if !fi.IsDir() {
			data, err := os.Open(file)
			if err != nil {
				return err
			}
			defer data.Close()

			// skipcq
			if _, err := io.Copy(tw, data); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return errors.WithStack(err)
	}

	if err := tw.Close(); err != nil {
		return errors.WithStack(err)
	}

	if err := gz.Close(); err != nil {
		return errors.WithStack(err)
	}

	return nil
}

func (p *Provider) BuildGet(app, id string) (*structs.Build, error) {
	b, err := p.buildGet(app, id)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	return b, nil
}

// buildKeepalive stays under the 55s Console waits for a response to start.
var buildKeepalive = 15 * time.Second

// withKeepalive runs fn, calling beat every buildKeepalive until it returns. A failed beat cancels fn.
func withKeepalive(ctx context.Context, beat func() error, fn func(context.Context) error) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	quit := make(chan struct{})
	done := make(chan struct{})

	defer func() {
		close(quit)
		<-done
	}()

	go func() {
		defer close(done)

		tick := time.NewTicker(buildKeepalive)
		defer tick.Stop()

		for {
			select {
			case <-quit:
				return
			case <-tick.C:
				if err := beat(); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()

	err := fn(ctx)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}

	return err
}

// skopeoCopyTimeout caps a single skopeo copy (multi-GB images need time).
const skopeoCopyTimeout = 30 * time.Minute

// maxConcurrentImports caps in-flight BuildImportImage calls per API pod.
var maxConcurrentImports = 4

// importSlots is a counting semaphore (buffered channel). Lazily initialized
// so tests can override maxConcurrentImports before first use.
var (
	importSlotsMu   sync.Mutex
	importSlotsOnce sync.Once
	importSlots     chan struct{}
)

// snapshotImportSlots returns the current semaphore channel under the mutex.
func snapshotImportSlots() chan struct{} {
	importSlotsMu.Lock()
	defer importSlotsMu.Unlock()
	importSlotsOnce.Do(func() {
		importSlots = make(chan struct{}, maxConcurrentImports)
	})
	return importSlots
}

// acquireImportSlotOn attempts a non-blocking semaphore acquire.
func acquireImportSlotOn(ch chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case ch <- struct{}{}:
		return true
	default:
		return false
	}
}

// releaseImportSlot frees one semaphore slot. No-op if none was acquired.
func releaseImportSlot(ch chan struct{}) {
	if ch == nil {
		return
	}
	select {
	case <-ch:
	default:
	}
}

// validImageRef allowlists docker-reference characters. Leading anchor blocks
// `-` prefix which skopeo would parse as a flag.
var validImageRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]*$`)

// isDangerousImageRef rejects flag-smuggling and malformed separator sequences.
func isDangerousImageRef(image string) bool {
	bad := []string{"//", "@-", ":-", "/-", "::", "@@", ":@", "/@"}
	for _, b := range bad {
		if strings.Contains(image, b) {
			return true
		}
	}
	if strings.HasSuffix(image, ":") || strings.HasSuffix(image, "@") || strings.HasSuffix(image, "/") {
		return true
	}
	return false
}

// Credential scrubbers run before storing error text in Build.Reason.
var credScrub = regexp.MustCompile(`(://)[A-Za-z0-9._+-]*:[^\s@/]+@`)
var bearerScrub = regexp.MustCompile(`([Bb]earer\s+)[A-Za-z0-9._~+/=-]{10,}`)
var registryAuthScrub = regexp.MustCompile(`([Xx]-[Rr]egistry-[Aa]uth:\s*)[A-Za-z0-9._~+/=-]+`)

func scrubCredentials(s string) string {
	s = credScrub.ReplaceAllString(s, "${1}[REDACTED]@")
	s = bearerScrub.ReplaceAllString(s, "${1}[REDACTED]")
	s = registryAuthScrub.ReplaceAllString(s, "${1}[REDACTED]")
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}

// parseRegistryHost extracts the registry host; defaults to docker.io.
func parseRegistryHost(image string) string {
	if i := strings.Index(image, "/"); i != -1 {
		first := image[:i]
		if strings.ContainsAny(first, ".:") || first == "localhost" {
			return first
		}
	}
	return "docker.io"
}

// writeImportAuthFile writes a temp auth.json for skopeo. Uses --authfile
// instead of --src-creds/--dest-creds to keep secrets out of /proc/cmdline.
// Caller must os.Remove(path).
func writeImportAuthFile(srcImage, srcUser, srcPass, destHost, destUser, destPass string) (string, error) {
	auths := map[string]map[string]string{}
	if srcUser != "" && srcPass != "" {
		srcHost := parseRegistryHost(srcImage)
		auths[srcHost] = map[string]string{"auth": base64.StdEncoding.EncodeToString([]byte(srcUser + ":" + srcPass))}
	}
	if destUser != "" && destHost != "" {
		// Strip repo path from destHost so skopeo's auth lookup matches.
		bareDest := destHost
		if i := strings.Index(bareDest, "/"); i != -1 {
			bareDest = bareDest[:i]
		}
		auths[bareDest] = map[string]string{"auth": base64.StdEncoding.EncodeToString([]byte(destUser + ":" + destPass))}
	}
	data, err := json.Marshal(map[string]map[string]map[string]string{"auths": auths})
	if err != nil {
		return "", errors.WithStack(err)
	}
	f, err := os.CreateTemp("", "convox-import-auth-*.json")
	if err != nil {
		return "", errors.WithStack(err)
	}
	path := f.Name()
	if err := os.Chmod(path, 0600); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", errors.WithStack(err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", errors.WithStack(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", errors.WithStack(err)
	}
	return path, nil
}

// finalizeImportImageBuild records terminal state. Falls back to captured build
// if BuildGet fails so the record is never stuck at "running".
func (p *Provider) finalizeImportImageBuild(app string, captured *structs.Build, runErr error) *structs.Build {
	fresh, getErr := p.BuildGet(app, captured.Id)
	if getErr != nil {
		fmt.Printf("err: BuildImportImage refresh %s: %+v\n", captured.Id, getErr)
		fresh = captured
	}
	fresh.Ended = time.Now().UTC()
	if runErr != nil {
		fresh.Status = "failed"
		fresh.Reason = scrubCredentials(runErr.Error())
	} else {
		fresh.Status = "complete"
		fresh.Reason = ""
	}
	if _, err := p.buildUpdate(fresh); err != nil {
		fmt.Printf("err: BuildImportImage final update %s: %+v\n", captured.Id, err)
	}
	return fresh
}

func (p *Provider) BuildImportImage(app, id, image string, opts structs.BuildImportImageOptions) error {
	if image == "" {
		return errors.WithStack(structs.ErrUnprocessable("image ref required"))
	}
	if !validImageRef.MatchString(image) || isDangerousImageRef(image) {
		return errors.WithStack(structs.ErrUnprocessable("invalid image ref: must start with a letter or digit, contain only A-Z a-z 0-9 . _ : / @ + -, and not include // @- :- or /-"))
	}

	b, err := p.BuildGet(app, id)
	if err != nil {
		return errors.WithStack(err)
	}

	// Reject re-invocation; buildUpdate below closes TOCTOU via K8s optimistic concurrency.
	if b.Status == "running" {
		return errors.WithStack(structs.ErrConflict("build %s is already importing; wait for completion before retrying", id))
	}

	if strings.TrimSpace(b.Manifest) == "" {
		return errors.WithStack(structs.ErrUnprocessable("build %s has no manifest; populate via BuildUpdate before BuildImportImage", id))
	}

	m, err := manifest.Load([]byte(b.Manifest), map[string]string{})
	if err != nil {
		return errors.WithStack(structs.ErrUnprocessable("manifest parse failed: %s", err.Error()))
	}
	if len(m.Services) == 0 {
		return errors.WithStack(structs.ErrUnprocessable("manifest has no services to relay"))
	}

	images := []appImage{{"build " + id, image}}
	for i := range m.Services {
		images = append(images, appImage{"service " + m.Services[i].Name, m.Services[i].Image})
	}
	if err := p.validateAppImages(app, images); err != nil {
		return errors.WithStack(err)
	}

	ns, err := p.Cluster.CoreV1().Namespaces().Get(context.TODO(), p.AppNamespace(app), am.GetOptions{})
	if err != nil {
		return errors.WithStack(err)
	}
	a, err := p.appFromNamespaceOnly(*ns)
	if err != nil {
		return errors.WithStack(err)
	}
	arch := a.Parameters[structs.AppParamBuildArch]
	if arch != "" && arch != "amd64" && arch != "arm64" {
		return errors.WithStack(structs.ErrUnprocessable("invalid BuildArch: %s, must be amd64 or arm64", arch))
	}

	// Acquire slot before flipping to running so rejection leaves build unchanged.
	importSlot := snapshotImportSlots()
	if !acquireImportSlotOn(importSlot) {
		return errors.WithStack(structs.ErrConflict("rack at concurrent-import cap (%d in flight); wait and retry", maxConcurrentImports))
	}

	b.Status = "running"
	b.Started = time.Now().UTC()
	b.Reason = ""
	if _, err := p.buildUpdate(b); err != nil {
		releaseImportSlot(importSlot)
		// Surface K8s 409 (stale ResourceVersion) as a clean conflict.
		if k8serrors.IsConflict(err) {
			return errors.WithStack(structs.ErrConflict("build %s is currently being modified; wait and retry", id))
		}
		return errors.WithStack(err)
	}

	var srcUser, srcPass string
	if opts.SrcCredsUser != nil {
		srcUser = *opts.SrcCredsUser
	}
	if opts.SrcCredsPass != nil {
		srcPass = *opts.SrcCredsPass
	}

	// Snapshot actor before goroutine launch; goroutine must not re-read p.ContextActor().
	capturedActor := p.ContextActor()

	// :start must be emitted synchronously before :done can fire.
	_ = p.EventSend("build:import-image:start", structs.EventSendOptions{
		Data: map[string]string{"actor": capturedActor, "app": app, "build": b.Id, "image": image},
	})

	// Value-copy for goroutine; nil Tags to avoid aliasing caller's map.
	captured := *b
	captured.Tags = nil
	go func() {
		var runErr error
		defer func() {
			// Release slot last so panics in finalize/EventSend don't leak.
			defer releaseImportSlot(importSlot)
			if r := recover(); r != nil {
				fmt.Printf("panic in BuildImportImage for build %s: %v\nstack: %s\n", captured.Id, r, debug.Stack())
				runErr = fmt.Errorf("panic during image import: %v", r)
			}
			final := p.finalizeImportImageBuild(app, &captured, runErr)
			_ = p.EventSend("build:import-image:done", structs.EventSendOptions{
				Data: map[string]string{"actor": capturedActor, "app": app, "build": captured.Id, "status": final.Status},
			})
		}()

		runErr = p.buildImportImageRun(app, &captured, m, image, srcUser, srcPass, arch)
	}()

	return nil
}

func (p *Provider) buildImportImageRun(app string, b *structs.Build, m *manifest.Manifest, imageRef, srcUser, srcPass, arch string) error {
	repo, _, err := p.Engine.RepositoryHost(app)
	if err != nil {
		return errors.WithStack(err)
	}
	destUser, destPass, err := p.Engine.RepositoryAuth(app)
	if err != nil {
		return errors.WithStack(err)
	}

	// Unified authfile keeps creds out of /proc/cmdline.
	authPath, err := writeImportAuthFile(imageRef, srcUser, srcPass, repo, destUser, destPass)
	if err != nil {
		return errors.WithStack(err)
	}
	defer func() { _ = os.Remove(authPath) }()

	for i := range m.Services {
		svc := &m.Services[i]
		src := imageRef
		if svc.Image != "" {
			src = svc.Image
		}
		if !validImageRef.MatchString(src) || isDangerousImageRef(src) {
			return fmt.Errorf("invalid image ref for service %s", svc.Name)
		}
		dst := fmt.Sprintf("%s:%s.%s", repo, svc.Name, b.Id)

		args := []string{"copy", "--authfile", authPath}
		if len(common.BuildArchs(os.Getenv("BUILD_ARCHS"))) > 0 {
			args = append(args, "--all")
		} else if arch != "" {
			args = append(args, "--override-arch", arch)
		}
		args = append(args, "--", fmt.Sprintf("docker://%s", src), fmt.Sprintf("docker://%s", dst))

		ctx, cancel := context.WithTimeout(context.Background(), skopeoCopyTimeout)
		out, runErr := p.skopeo(ctx, repo, args...)
		cancel()
		if runErr != nil {
			return fmt.Errorf("image relay failed for service %s: %s (output: %s)", svc.Name, runErr, strings.TrimSpace(string(out)))
		}
	}

	return nil
}

func (p *Provider) BuildImport(app string, r io.Reader) (*structs.Build, error) {
	return p.ImportBuild(p, app, r)
}

// ImportBuild creates a build from an archive of ExportBuild and stores its logs in s.
func (p *Provider) ImportBuild(s ObjectStorage, app string, r io.Reader) (*structs.Build, error) {
	var source structs.Build

	// set up the new build
	target := structs.NewBuild(app)
	target.Started = time.Now().UTC()

	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	tr := tar.NewReader(gz)
	tmp, err := os.MkdirTemp(os.TempDir(), "")
	imgBySvc := map[string]string{}

	if err != nil {
		return nil, fmt.Errorf("failed to create img tmp directory - %s", err.Error())
	}

	defer os.RemoveAll(tmp)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}

		if err != nil {
			return nil, errors.WithStack(err)
		}

		if header.Typeflag != tar.TypeReg {
			continue
		}

		if strings.HasSuffix(header.Name, ".tar") {
			path, err := common.SafeExtractPath(tmp, header.Name)
			if err != nil {
				return nil, errors.WithStack(err)
			}

			f, err := os.Create(path)
			if err != nil {
				return nil, errors.Errorf("failed to untar image - %s", err.Error())
			}

			// skipcq
			_, err = io.Copy(f, tr)
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return nil, errors.Errorf("failed to write image - %s", err.Error())
			}

			svc := strings.Split(header.Name, ".")[0]
			imgBySvc[svc] = f.Name()
		}

		if header.Name == buildLogsFile {
			if err := saveFile(filepath.Join(tmp, buildLogsFile), tr); err != nil {
				return nil, err
			}
		}

		if header.Name == "build.json" {
			data, err := io.ReadAll(tr)
			if err != nil {
				return nil, errors.WithStack(err)
			}

			if err := json.Unmarshal(data, &source); err != nil {
				return nil, errors.WithStack(err)
			}

			target.Id = structs.NewBuild(app).Id
		}
	}

	// a disconnect cancels the request only once its body has been read to the end
	if _, err := io.Copy(io.Discard, r); err != nil {
		return nil, errors.WithStack(err)
	}

	repo, _, err := p.Engine.RepositoryHost(app)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	user, pass, err := p.Engine.RepositoryAuth(app)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	started := false

	// leading spaces keep the response valid JSON
	beat := func() error {
		w, ok := r.(http.ResponseWriter)
		if !ok {
			return nil
		}

		if !started {
			started = true
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
		}

		if _, err := w.Write([]byte(" ")); err != nil {
			return errors.WithStack(err)
		}

		if f, ok := r.(http.Flusher); ok {
			f.Flush()
		}

		return nil
	}

	err = withKeepalive(p.Context(), beat, func(ctx context.Context) error {
		for svc, img := range imgBySvc {
			dst := fmt.Sprintf("%s:%s.%s", repo, svc, target.Id)

			out, err := p.skopeo(ctx, repo, "--tmpdir", tmp, "copy", "--all", "--dest-creds", fmt.Sprintf("%s:%s", user, pass), fmt.Sprintf("oci-archive:%s", img), fmt.Sprintf("docker://%s", dst))
			if err != nil {
				return errors.Errorf("failed to push image - %s\n%s", err, out)
			}
		}

		return nil
	})
	if err != nil {
		return nil, errors.WithStack(err)
	}

	logs, err := importBuildLogs(s, app, target.Id, filepath.Join(tmp, buildLogsFile))
	if err != nil {
		fmt.Printf("err: import logs of build %s: %+v\n", target.Id, err)
	}
	if _, ok := appObjectKey(app, source.Logs); ok && logs == "" {
		logs = source.Logs
	}

	target.Description = source.Description
	target.Ended = time.Now().UTC()
	target.Logs = logs
	target.Manifest = source.Manifest

	if _, err := p.buildCreate(target); err != nil {
		return nil, errors.WithStack(err)
	}

	rr, err := p.ReleaseCreate(app, structs.ReleaseCreateOptions{Build: options.String(target.Id)})
	if err != nil {
		return nil, errors.WithStack(err)
	}

	target.Status = "complete"
	target.Release = rr.Id

	if _, err := p.buildUpdate(target); err != nil {
		return nil, errors.WithStack(err)
	}

	return target, nil
}

// buildLogsFile is the archive entry that holds the logs of an exported build.
const buildLogsFile = "build.log"

func exportBuildLogs(s ObjectStorage, app string, b *structs.Build, file string) error {
	if b.Logs == "" {
		return nil
	}

	r, err := StoredBuildLogs(s, app, b)
	if err != nil {
		return err
	}
	defer r.Close()

	if err := saveFile(file, r); err != nil {
		os.Remove(file)
		return err
	}

	return nil
}

func importBuildLogs(s ObjectStorage, app, id, file string) (string, error) {
	f, err := os.Open(file)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", errors.WithStack(err)
	}
	defer f.Close()

	o, err := s.ObjectStore(app, fmt.Sprintf("build/%s/logs", id), f, structs.ObjectStoreOptions{})
	if err != nil {
		return "", errors.WithStack(err)
	}

	return o.Url, nil
}

func saveFile(file string, r io.Reader) error {
	f, err := os.Create(file)
	if err != nil {
		return errors.WithStack(err)
	}

	_, err = io.Copy(f, r)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}

	return errors.WithStack(err)
}

// buildPod finds the build pod wherever it actually runs; label-aware routing
// can change between pod creation and the call that looks for it.
func (p *Provider) buildPod(app, process string) (*ac.Pod, string, error) {
	ns := p.processBuildNamespace(app)
	pd, err := p.Cluster.CoreV1().Pods(ns).Get(context.TODO(), process, am.GetOptions{})
	switch {
	case err == nil:
		return pd, ns, nil
	case !k8serrors.IsNotFound(err):
		return nil, ns, errors.WithStack(err)
	}

	alt := p.buildNamespace(app)
	if alt == ns {
		alt = p.AppNamespace(app)
	}
	pd, err = p.Cluster.CoreV1().Pods(alt).Get(context.TODO(), process, am.GetOptions{})
	switch {
	case err == nil:
		return pd, alt, nil
	case !k8serrors.IsNotFound(err):
		return nil, ns, errors.WithStack(err)
	}

	return nil, ns, nil
}

func (p *Provider) buildLogsNamespace(app, process string) string {
	_, ns, _ := p.buildPod(app, process)
	return ns
}

func (p *Provider) BuildLogs(app, id string, opts structs.LogsOptions) (io.ReadCloser, error) {
	b, err := p.BuildGet(app, id)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	opts.Since = nil

	switch b.Status {
	case "running":
		if b.Process == "" {
			return nil, fmt.Errorf("build %s has running status but no process ID", id)
		}
		return p.processLogsNamespace(p.buildLogsNamespace(app, b.Process), b.Process, "build pod", opts)
	case "created":
		return p.buildLogsStreamFromCreated(app, id, opts)
	default:
		return StoredBuildLogs(p, app, b)
	}
}

func (p *Provider) buildLogsStreamFromCreated(app, id string, opts structs.LogsOptions) (io.ReadCloser, error) {
	r, w := io.Pipe()
	go p.streamBuildLogsFromCreated(w, app, id, opts)
	return r, nil
}

func (p *Provider) streamBuildLogsFromCreated(w io.WriteCloser, app, id string, opts structs.LogsOptions) {
	defer w.Close()

	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("panic in streamBuildLogsFromCreated for build %s: %v\nstack: %s\n", id, r, debug.Stack())
		}
	}()

	timeout := time.After(5 * time.Minute)
	tick := time.NewTicker(1 * time.Second)
	defer tick.Stop()

	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()

	startTime := time.Now()
	useDirectAPI := false

	for {
		select {
		case <-timeout:
			fmt.Fprintf(w, "build %s did not start within 5 minutes\n", id)
			return

		case <-heartbeat.C:
			if _, err := fmt.Fprintf(w, "waiting for build to start...\n"); err != nil {
				return
			}

		case <-tick.C:
			if !useDirectAPI && time.Since(startTime) >= 10*time.Second {
				useDirectAPI = true
			}

			b, err := p.getBuildStatus(app, id, useDirectAPI)
			if err != nil {
				fmt.Printf("err: build status check for %s: %+v\n", id, err)
				continue
			}

			switch b.Status {
			case "running":
				if b.Process == "" {
					continue
				}
				tick.Stop()
				heartbeat.Stop()
				p.streamProcessLogs(w, p.buildLogsNamespace(app, b.Process), b.Process, "build pod", opts)
				return
			case "failed", "complete":
				p.writeStoredBuildLogs(w, app, id, b)
				return
			case "created":
				continue
			default:
				fmt.Fprintf(w, "unexpected build status: %s\n", b.Status)
				return
			}
		}
	}
}

func (p *Provider) getBuildStatus(app, id string, useDirectAPI bool) (*structs.Build, error) {
	if useDirectAPI {
		kb, err := p.Convox.ConvoxV1().Builds(p.AppNamespace(app)).Get(
			strings.ToLower(id), am.GetOptions{},
		)
		if err != nil {
			return nil, err
		}
		return p.buildUnmarshal(kb)
	}
	return p.BuildGet(app, id)
}

func (p *Provider) writeStoredBuildLogs(w io.Writer, app, id string, b *structs.Build) {
	if b.Logs == "" {
		if b.Status == "failed" {
			fmt.Fprintf(w, "build failed -- no build logs available\n")
		}
		return
	}

	r, err := StoredBuildLogs(p, app, b)
	if err != nil {
		fmt.Printf("err: fetch stored logs for build %s: %+v\n", id, err)
		return
	}
	defer r.Close()
	_, _ = io.Copy(w, r)
}

// ObjectStorage is the object store of the provider that embeds Provider.
type ObjectStorage interface {
	ObjectFetch(app, key string) (io.ReadCloser, error)
	ObjectStore(app, key string, r io.Reader, opts structs.ObjectStoreOptions) (*structs.Object, error)
}

// StoredBuildLogs reads the logs of a build of app from s.
func StoredBuildLogs(s ObjectStorage, app string, b *structs.Build) (io.ReadCloser, error) {
	key, ok := appObjectKey(app, b.Logs)
	if !ok {
		return nil, errors.WithStack(BuildLogsMissing(b))
	}

	return s.ObjectFetch(app, key)
}

// appObjectKey returns the key of an object:// address, and false when it is not an object of app.
func appObjectKey(app, address string) (string, bool) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "object" || u.Host != app || u.User != nil {
		return "", false
	}

	return u.Path, !slices.Contains(strings.Split(u.Path, "/"), "..")
}

// BuildLogsMissing is the error for a build that stored no logs.
func BuildLogsMissing(b *structs.Build) error {
	if b.Reason != "" {
		return fmt.Errorf("build failed: %s", b.Reason)
	}

	return fmt.Errorf("unable to read logs for build: %s", b.Id)
}

func (p *Provider) BuildList(app string, opts structs.BuildListOptions) (structs.Builds, error) {
	_, err := p.AppGet(app)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	limit := common.DefaultInt(opts.Limit, 10)

	bs, err := p.buildList(app, limit)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	sort.Slice(bs, func(i, j int) bool { return bs[i].Started.After(bs[j].Started) })

	if len(bs) > limit {
		bs = bs[0:limit]
	}

	return bs, nil
}

func (p *Provider) BuildUpdate(app, id string, opts structs.BuildUpdateOptions) (*structs.Build, error) {
	b, err := p.BuildGet(app, id)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	if opts.Ended != nil {
		b.Ended = *opts.Ended
	}

	if opts.Entrypoint != nil {
		b.Entrypoint = *opts.Entrypoint
	}

	if opts.Logs != nil {
		if _, ok := appObjectKey(app, *opts.Logs); !ok && strings.HasPrefix(*opts.Logs, "object://") {
			return nil, structs.ErrBadRequest("invalid build logs: %s", *opts.Logs)
		}
		b.Logs = *opts.Logs
	}

	if opts.Manifest != nil {
		b.Manifest = *opts.Manifest
	}

	if opts.Release != nil {
		b.Release = *opts.Release
	}

	if opts.Started != nil {
		b.Started = *opts.Started
	}

	if opts.Status != nil {
		b.Status = *opts.Status
		if b.Status == "complete" {
			b.Reason = ""
		}
	}

	if _, err := p.buildUpdate(b); err != nil {
		return nil, errors.WithStack(err)
	}

	return b, nil
}

func (p *Provider) buildAuth(b *structs.Build) ([]byte, error) {
	type authEntry struct {
		Username string
		Password string
		Rack     bool `json:",omitempty"`
	}

	scoped := p.BuildRegistryScope == "app"

	auth := map[string]authEntry{}

	rs, err := p.RegistryList()
	if err != nil {
		return nil, errors.WithStack(err)
	}

	for _, r := range rs {
		un, pw, err := p.Engine.RegistryAuth(r.Server, r.Username, r.Password)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		auth[r.Server] = authEntry{
			Username: un,
			Password: pw,
			Rack:     scoped && r.Username == "" && un != "",
		}
	}

	repo, remote, err := p.Engine.RepositoryHost(b.App)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	if remote {
		user, pass, err := p.Engine.RepositoryAuth(b.App)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		if user != "" {
			auth[repo] = authEntry{
				Username: user,
				Password: pass,
				Rack:     scoped,
			}
		}
	}

	data, err := json.Marshal(auth)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	return data, nil
}

func (p *Provider) buildCreate(b *structs.Build) (*structs.Build, error) {
	kb, err := p.Convox.ConvoxV1().Builds(p.AppNamespace(b.App)).Create(p.buildMarshal(b))
	if err != nil {
		return nil, errors.WithStack(err)
	}

	return p.buildUnmarshal(kb)
}

// skipcq
func (p *Provider) buildGet(app, id string) (*structs.Build, error) {
	kb, err := p.GetBuildFromInformer(strings.ToLower(id), p.AppNamespace(app))
	if err != nil {
		return nil, errors.WithStack(err)
	}

	return p.buildUnmarshal(kb)
}

// skipcq
func (p *Provider) buildList(app string, limit int) (structs.Builds, error) {
	kbs, err := p.ListBuildsFromInformer(p.AppNamespace(app), "", limit)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	bs := structs.Builds{}

	for _, kb := range kbs.Items {
		b, err := p.buildUnmarshal(&kb)
		if err != nil {
			return nil, errors.WithStack(err)
		}

		bs = append(bs, *b)
	}

	return bs, nil
}

// skipcq
func (p *Provider) buildMarshal(b *structs.Build) *ca.Build {
	return &ca.Build{
		ObjectMeta: am.ObjectMeta{
			Annotations: map[string]string{
				"git-sha": b.GitSha,
			},
			Namespace: p.AppNamespace(b.App),
			Name:      strings.ToLower(b.Id),
			Labels: map[string]string{
				"system": "convox",
				"rack":   p.Name,
				"app":    b.App,
			},
		},
		Spec: ca.BuildSpec{
			Description: b.Description,
			Ended:       b.Ended.UTC().Format(common.SortableTime),
			Entrypoint:  b.Entrypoint,
			Logs:        b.Logs,
			Manifest:    b.Manifest,
			Process:     b.Process,
			Reason:      b.Reason,
			Release:     b.Release,
			Started:     b.Started.UTC().Format(common.SortableTime),
			Status:      b.Status,
		},
	}
}

// skipcq
func (p *Provider) buildUnmarshal(kb *ca.Build) (*structs.Build, error) {
	started, err := time.Parse(common.SortableTime, kb.Spec.Started)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	ended, err := time.Parse(common.SortableTime, kb.Spec.Ended)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	b := &structs.Build{
		App:         kb.ObjectMeta.Labels["app"],
		Description: kb.Spec.Description,
		Ended:       ended,
		Entrypoint:  kb.Spec.Entrypoint,
		GitSha:      kb.ObjectMeta.Annotations["git-sha"],
		Id:          strings.ToUpper(kb.ObjectMeta.Name),
		Logs:        kb.Spec.Logs,
		Manifest:    kb.Spec.Manifest,
		Process:     kb.Spec.Process,
		Reason:      kb.Spec.Reason,
		Release:     kb.Spec.Release,
		Started:     started,
		Status:      kb.Spec.Status,
	}

	return b, nil
}

// skipcq
func (p *Provider) buildUpdate(b *structs.Build) (*structs.Build, error) {
	kbo, err := p.GetBuildFromInformer(strings.ToLower(b.Id), p.AppNamespace(b.App))
	if err != nil {
		return nil, errors.WithStack(err)
	}

	kbn := p.buildMarshal(b)

	kbn.ObjectMeta = kbo.ObjectMeta

	kb, err := p.Convox.ConvoxV1().Builds(p.AppNamespace(b.App)).Update(kbn)
	if err != nil {
		return nil, errors.WithStack(err)
	}

	return p.buildUnmarshal(kb)
}
