package cli

import (
	"fmt"
	"regexp"

	"github.com/convox/convox/pkg/rack"
	"github.com/convox/convox/sdk"
	"github.com/convox/stdcli"
	"github.com/convox/stdsdk"
	utilversion "k8s.io/apimachinery/pkg/util/version"
	"k8s.io/apimachinery/pkg/version"
)

var k8sVersionPinRe = regexp.MustCompile(`^1\.[1-9][0-9]*\.(0|[1-9][0-9]*)$`)

func checkK8sVersionPin(c *stdcli.Context, r rack.Rack, pin string) error {
	want, err := utilversion.ParseGeneric(pin)
	if err != nil {
		return err
	}

	cl, err := r.Client()
	if err != nil {
		return err
	}

	var running *utilversion.Version
	if s, err := cl.SystemGet(); err == nil {
		if isVersionLessThan(s.Version, "3.26.3") {
			return fmt.Errorf("param 'k8s_version_pin' requires rack version 3.26.3 or later, this rack runs %s", s.Version)
		}
		running = runningK8sVersion(cl)
	}
	if running == nil {
		fmt.Fprintln(c.Writer().Stderr, "WARNING: could not read the versions this rack runs, k8s_version_pin was not checked against them")
		return nil
	}

	if want.Major() != running.Major() || want.Minor() != running.Minor() {
		return fmt.Errorf("param 'k8s_version_pin' must be a %d.%d version, this rack runs Kubernetes %s", running.Major(), running.Minor(), running)
	}
	if want.LessThan(running) {
		return fmt.Errorf("param 'k8s_version_pin' cannot be below %s, the version this rack runs: AKS does not downgrade a cluster", running)
	}

	return nil
}

func runningK8sVersion(cl sdk.Interface) *utilversion.Version {
	// The Kubernetes /version route answers 415 to the application/octet-stream that stdsdk sends by default.
	opts := stdsdk.RequestOptions{Headers: stdsdk.Headers{"Content-Type": "application/json"}}

	var info version.Info
	if err := cl.Get("/kubernetes/version", opts, &info); err != nil {
		return nil
	}

	v, err := utilversion.ParseGeneric(info.GitVersion)
	if err != nil {
		return nil
	}

	return v
}
