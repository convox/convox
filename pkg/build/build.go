package build

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"path/filepath"
	"time"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/exec"
)

type Engine interface {
	Build(bb *Build, dir string) error
	Login(bb *Build) error
}

type Options struct {
	App         string
	Auth        string
	BuildArgs   []string
	Cache       bool
	Development bool
	EnvWrapper  bool
	Id          string
	Manifest    string
	Output      io.Writer
	Push        string
	Rack        string
	Source      string
	Terminal    bool
}

type Build struct {
	Options
	Exec     exec.Interface
	Provider structs.Provider
	Engine   Engine
	logs     bytes.Buffer
	writer   io.Writer
}

// PrintedError is a build failure that Execute has already written to the build output.
type PrintedError struct {
	err error
}

func (e PrintedError) Error() string {
	return e.err.Error()
}

func (e PrintedError) Unwrap() error {
	return e.err
}

func New(rack structs.Provider, opts Options, engine Engine) (*Build, error) {
	b := &Build{Options: opts}

	b.Exec = &exec.Exec{}

	b.Engine = engine

	b.Manifest = common.CoalesceString(b.Manifest, "convox.yml")

	b.Provider = rack

	b.logs = bytes.Buffer{}

	if opts.Output != nil {
		b.writer = io.MultiWriter(opts.Output, &b.logs)
	} else {
		b.writer = io.MultiWriter(os.Stdout, &b.logs)
	}

	return b, nil
}

func (bb *Build) Execute() error {
	if err := bb.execute(); err != nil {
		return bb.fail(err)
	}

	return nil
}

func (bb *Build) Printf(format string, args ...interface{}) {
	fmt.Fprintf(bb.writer, format, args...)
}

func (bb *Build) warnResourceNames(m *manifest.Manifest) {
	for _, c := range m.Resources.NameConflicts() {
		bb.Printf("WARNING: resources %s and %s differ only in digits, so both get the same URL and only one of them is in use. Renaming or removing either one can delete its data, and the one not in use can still hold data from before the other was added. \"convox resources\" shows the URL: an RDS or ElastiCache host is named after the one in use, otherwise the one listed is in use.\n", c[0], c[1])
	}
}

func (bb *Build) buildEnvs() (map[string]string, error) {
	env := map[string]string{}
	for _, v := range bb.BuildArgs {
		parts := strings.SplitN(v, "=", 2)
		if len(parts) != 2 {
			if len(parts) == 1 {
				if parts[0] == "RACK_URL" {
					bb.Printf("Skipping build argument RACK_URL: pass RACK_URL=<url> to set it\n")
					continue
				}
				if passthroughBuildArg(parts[0]) && os.Getenv(parts[0]) != "" {
					env[parts[0]] = bb.buildArgValue(parts[0])
				}
				continue
			}
			return env, fmt.Errorf("invalid build args: %s", v)
		}
		env[parts[0]] = parts[1]
	}

	return env, nil
}

// buildArgValue returns the build's own value for name; BUILD_AUTH leaves out the rack's registry logins, on AWS only with BUILD_REGISTRY_SCOPE=app.
func (bb *Build) buildArgValue(name string) string {
	v := os.Getenv(name)

	if name != "BUILD_AUTH" || (os.Getenv("PROVIDER") == "aws" && os.Getenv("BUILD_REGISTRY_SCOPE") != "app") {
		return v
	}

	var auth map[string]json.RawMessage

	if err := json.Unmarshal([]byte(v), &auth); err != nil {
		return "{}"
	}

	delete(auth, bb.Push)

	for host, entry := range auth {
		var e struct{ Rack bool }
		if err := json.Unmarshal(entry, &e); err == nil && e.Rack {
			delete(auth, host)
		}
	}

	data, err := json.Marshal(auth)
	if err != nil {
		return "{}"
	}

	return string(data)
}

func passthroughBuildArg(name string) bool {
	if os.Getenv("CONVOX_TID") == "" {
		return true
	}
	switch name {
	case "BUILD_APP", "BUILD_DEVELOPMENT", "BUILD_GENERATION", "BUILD_GIT_SHA", "BUILD_ID", "BUILD_MANIFEST", "BUILD_RACK":
		return true
	}
	return false
}

func (bb *Build) execute() error {
	if _, err := bb.Provider.BuildGet(bb.App, bb.Id); err != nil {
		return err
	}

	if err := bb.Engine.Login(bb); err != nil {
		return err
	}

	dir, err := bb.prepareSource()
	if err != nil {
		return err
	}

	data, err := os.ReadFile(filepath.Join(dir, bb.Manifest))
	if err != nil {
		return err
	}

	if _, err := bb.Provider.BuildUpdate(bb.App, bb.Id, structs.BuildUpdateOptions{Manifest: options.String(string(data))}); err != nil {
		return err
	}

	if err := bb.Engine.Build(bb, dir); err != nil {
		return err
	}

	if err := bb.success(); err != nil {
		return err
	}

	return nil
}

func (bb *Build) prepareSource() (string, error) {
	u, err := url.Parse(bb.Source)
	if err != nil {
		return "", err
	}

	switch u.Scheme {
	case "dir":
		return u.Path, nil
	case "object":
		return bb.prepareSourceObject(u.Host, u.Path)
	default:
		return "", fmt.Errorf("unknown source type")
	}
}

func (bb *Build) prepareSourceObject(app, key string) (string, error) {
	dir, err := os.MkdirTemp(os.TempDir(), "")
	if err != nil {
		return "", err
	}

	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}

	if err := os.Chdir(dir); err != nil {
		return "", err
	}
	defer os.Chdir(cwd)

	r, err := bb.Provider.ObjectFetch(app, key)
	if err != nil {
		return "", err
	}

	gz, err := gzip.NewReader(r)
	if err != nil {
		return "", err
	}

	if err := common.Unarchive(gz, "."); err != nil {
		return "", err
	}

	return dir, nil
}

func (bb *Build) success() error {
	logs, err := bb.storeLogs()
	if err != nil {
		return err
	}

	opts := structs.BuildUpdateOptions{
		Ended: options.Time(time.Now().UTC()),
		Logs:  options.String(logs.Url),
	}

	if _, err := bb.Provider.BuildUpdate(bb.App, bb.Id, opts); err != nil {
		return err
	}

	r, err := bb.Provider.ReleaseCreate(bb.App, structs.ReleaseCreateOptions{Build: options.String(bb.Id)})
	if err != nil {
		return err
	}

	opts = structs.BuildUpdateOptions{
		Release: options.String(r.Id),
		Status:  options.String("complete"),
	}

	if _, err := bb.Provider.BuildUpdate(bb.App, bb.Id, opts); err != nil {
		return err
	}

	bb.Provider.EventSend("build:create", structs.EventSendOptions{Data: map[string]string{"app": bb.App, "id": bb.Id, "release_id": r.Id}})

	return nil
}

func (bb *Build) fail(buildError error) error {
	bb.Printf("ERROR: %s\n", buildError)

	bb.Provider.EventSend("build:create", structs.EventSendOptions{Data: map[string]string{"app": bb.App, "id": bb.Id}, Error: options.String(buildError.Error())})

	logs, err := bb.storeLogs()
	if err != nil {
		return err
	}

	opts := structs.BuildUpdateOptions{
		Ended:  options.Time(time.Now().UTC()),
		Logs:   options.String(logs.Url),
		Status: options.String("failed"),
	}

	if _, err := bb.Provider.BuildUpdate(bb.App, bb.Id, opts); err != nil {
		return err
	}

	return PrintedError{err: buildError}
}

func (bb *Build) storeLogs() (*structs.Object, error) {
	// Pod log streams drop the \r of CRLF line endings, and the CLI compares its
	// streamed byte count against this stored copy.
	logs := bytes.ReplaceAll(bb.logs.Bytes(), []byte("\r\n"), []byte("\n"))
	return bb.Provider.ObjectStore(bb.App, fmt.Sprintf("build/%s/logs", bb.Id), bytes.NewReader(logs), structs.ObjectStoreOptions{})
}
