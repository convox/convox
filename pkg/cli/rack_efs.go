package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/manifest"
	"github.com/convox/convox/pkg/rack"
)

// checkEfsInUse refuses to turn EFS off while a service has a volume on it, since the filesystem is deleted under its processes.
func checkEfsInUse(r rack.Rack, params, currentParams map[string]string) error {
	if on, _ := strconv.ParseBool(currentParams["efs_csi_driver_enable"]); !on || params["efs_csi_driver_enable"] != "false" {
		return nil
	}

	client, err := r.Client()
	if err != nil {
		return err
	}

	as, err := client.AppList()
	if err != nil {
		return fmt.Errorf("could not check for EFS volumes: %w\n  Re-run with --force to skip the check", err)
	}

	used := []string{}

	for i := range as {
		if as[i].Release == "" {
			continue
		}

		m, _, err := common.ReleaseManifest(client, as[i].Name, as[i].Release)
		if err != nil {
			return fmt.Errorf("could not check %s for EFS volumes: %w\n  Re-run with --force to skip the check", as[i].Name, err)
		}

		for j := range m.Services {
			if usesEfs(&m.Services[j]) {
				used = append(used, fmt.Sprintf("%s/%s", as[i].Name, m.Services[j].Name))
			}
		}
	}

	if len(used) > 0 {
		return fmt.Errorf("services still have EFS volumes: %s\n"+
			"  Turning EFS off deletes the rack's EFS filesystem and everything on it, and running processes hang on every read and write to an EFS volume.\n"+
			"  Remove each awsEfs volume, and each stateful service whose persistentVolumeClaim is on EFS, and deploy first. Re-run with --force to proceed anyway",
			strings.Join(used, ", "))
	}

	return nil
}

func usesEfs(s *manifest.Service) bool {
	for _, v := range s.VolumeOptions {
		if v.AwsEfs != nil {
			return true
		}
		if v.PersistentVolumeClaim != nil && strings.HasPrefix(v.PersistentVolumeClaim.StorageClass, "efs-sc") {
			return true
		}
	}

	return false
}
