package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"runtime"
	"strings"

	"github.com/convox/convox/sdk"
	"github.com/convox/stdcli"
	"github.com/inconshreveable/go-update"
)

func init() {
	registerWithoutProvider("update", "update the cli", Update, stdcli.CommandOptions{
		Flags:    []stdcli.Flag{flagRack},
		Validate: stdcli.ArgsMax(1),
	})
}

func Update(_ sdk.Interface, c *stdcli.Context) error {
	arch := hostArch()

	binary, err := releaseBinary(runtime.GOOS, arch)
	if err != nil {
		return err
	}

	version := c.Arg(0)
	current := c.Version()

	if version == "" {
		v, err := latestRelease()
		if err != nil {
			return fmt.Errorf("could not fetch latest release: %s", err)
		}
		version = v
	}

	if version == current && arch == runtime.GOARCH {
		c.Writef("No update to be performed\n")
		return nil
	}

	asset := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", Image, version, binary)

	res, err := http.Get(asset)
	if err != nil {
		return err
	}

	if res.StatusCode != 200 {
		return fmt.Errorf("invalid version")
	}

	defer res.Body.Close()

	c.Startf("Updating to <release>%s</release>", version)

	if err := update.Apply(res.Body, update.Options{}); err != nil {
		return err
	}

	return c.OK()
}

func releaseBinary(goos, goarch string) (string, error) {
	suffix := ""
	if goarch == "arm64" {
		suffix = "-arm64"
	}

	switch goos {
	case "darwin":
		return "convox-macos" + suffix, nil
	case "linux":
		return "convox-linux" + suffix, nil
	default:
		return "", fmt.Errorf("unknown platform: %s", goos)
	}
}

// hostArch differs from runtime.GOARCH when an Intel binary runs under Rosetta.
func hostArch() string {
	if runtime.GOOS == "darwin" && runtime.GOARCH == "amd64" {
		out, err := exec.Command("/usr/sbin/sysctl", "-n", "sysctl.proc_translated").Output()
		if err == nil && strings.TrimSpace(string(out)) == "1" {
			return "arm64"
		}
	}

	return runtime.GOARCH
}

func latestRelease() (string, error) {
	var release struct {
		Tag string `json:"tag_name"`
	}

	err := getGitHubReleaseData(fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", Image), &release)
	if err != nil {
		return "", err
	}

	return release.Tag, nil
}

func getGitHubReleaseData(url string, response interface{}) error {
	res, err := http.Get(url)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	data, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}

	if err := json.Unmarshal(data, &response); err != nil {
		return err
	}

	return nil
}
