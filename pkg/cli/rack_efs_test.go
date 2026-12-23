package cli_test

import (
	"errors"
	"testing"
	"time"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
)

const (
	efsManifest = `services:
  web:
    volumeOptions:
      - awsEfs:
          id: data
          accessMode: ReadWriteMany
          mountPath: /data
`
	efsSecondManifest = `services:
  web:
    port: 3000
  worker:
    volumeOptions:
      - emptyDir:
          id: tmp
          mountPath: /tmp/work
      - awsEfs:
          id: data
          accessMode: ReadWriteMany
          mountPath: /data
          storageClass: efs-sc-777
`
	efsHandleManifest = `services:
  web:
    volumeOptions:
      - awsEfs:
          id: data
          accessMode: ReadWriteMany
          mountPath: /data
          volumeHandle: fs-1::fsap-1
`
	efsStatefulManifest = `services:
  db:
    stateful: true
    volumeOptions:
      - persistentVolumeClaim:
          id: data
          mountPath: /data
          size: 1Gi
          storageClass: efs-sc-775
`
	noEfsManifest = `services:
  web:
    volumeOptions:
      - emptyDir:
          id: tmp
          mountPath: /tmp/work
  db:
    stateful: true
    volumeOptions:
      - persistentVolumeClaim:
          id: data
          mountPath: /data
          size: 1Gi
          storageClass: gp3
      - persistentVolumeClaim:
          id: logs
          mountPath: /logs
          size: 1Gi
`
)

func TestRackParamsSetEfsDisable(t *testing.T) {
	on := map[string]string{"efs_csi_driver_enable": "true"}
	off := map[string]string{"efs_csi_driver_enable": "false"}

	apps := func(manifests ...string) func(i *mocksdk.Interface) {
		return func(i *mocksdk.Interface) {
			names := []string{"app1", "app2", "app3"}
			as := structs.Apps{{Name: "empty"}}
			for n, m := range manifests {
				as = append(as, structs.App{Name: names[n], Release: "R" + names[n]})
				i.On("ReleaseGet", names[n], "R"+names[n]).Return(&structs.Release{Manifest: m}, nil)
			}
			i.On("AppList").Return(as, nil)
		}
	}

	tests := []struct {
		name    string
		args    string
		current map[string]string
		setup   func(i *mocksdk.Interface)
		update  map[string]string
		err     string
	}{
		{"default class", "efs_csi_driver_enable=false", on, apps(efsManifest), nil, "services still have EFS volumes: app1/web\n" +
			"  Turning EFS off deletes the rack's EFS filesystem and everything on it, and running processes hang on every read and write to an EFS volume.\n" +
			"  Remove each awsEfs volume, and each stateful service whose persistentVolumeClaim is on EFS, and deploy first. Re-run with --force to proceed anyway"},
		{"every service is named", "efs_csi_driver_enable=false", on, apps(efsManifest, noEfsManifest, efsSecondManifest), nil, "services still have EFS volumes: app1/web, app3/worker\n"},
		{"volume handle", "efs_csi_driver_enable=false", on, apps(efsHandleManifest), nil, "services still have EFS volumes: app1/web\n"},
		{"stateful service", "efs_csi_driver_enable=false", on, apps(efsStatefulManifest), nil, "services still have EFS volumes: app1/db\n"},
		{"with another parameter", "idle_timeout=600 efs_csi_driver_enable=false", on, apps(efsManifest), nil, "services still have EFS volumes: app1/web\n"},
		{"numeric values", "efs_csi_driver_enable=0", map[string]string{"efs_csi_driver_enable": "1"}, apps(efsManifest), nil, "services still have EFS volumes: app1/web\n"},
		{"forced", "efs_csi_driver_enable=false --force", on, nil, off, ""},
		{"unused", "efs_csi_driver_enable=false", on, apps(noEfsManifest, ""), off, ""},
		{"already off", "efs_csi_driver_enable=false", off, nil, off, ""},
		{"never set", "efs_csi_driver_enable=false", map[string]string{}, nil, off, ""},
		{"turned on", "efs_csi_driver_enable=true", off, nil, on, ""},
		{"another parameter", "idle_timeout=600", on, nil, map[string]string{"idle_timeout": "600"}, ""},
		{"apps unreadable", "efs_csi_driver_enable=false", on, func(i *mocksdk.Interface) {
			i.On("AppList").Return(nil, errors.New("err1"))
		}, nil, "could not check for EFS volumes: err1\n  Re-run with --force to skip the check"},
		{"release unreadable", "efs_csi_driver_enable=false", on, func(i *mocksdk.Interface) {
			i.On("AppList").Return(structs.Apps{{Name: "app1", Release: "R1"}}, nil)
			i.On("ReleaseGet", "app1", "R1").Return(nil, errors.New("err1"))
		}, nil, "could not check app1 for EFS volumes: err1\n  Re-run with --force to skip the check"},
		{"manifest does not parse", "efs_csi_driver_enable=false", on, apps("services: ["), nil, "could not check app1 for EFS volumes: "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
				s := fxSystem()
				s.Provider = "aws"
				s.Parameters = tt.current
				i.On("SystemGet").Return(s, nil)
				if tt.setup != nil {
					tt.setup(i)
				}
				if tt.update != nil {
					i.On("SystemUpdate", structs.SystemUpdateOptions{Parameters: tt.update}).Return(nil)
				}

				res, err := testExecute(e, "rack params set "+tt.args, nil)
				require.NoError(t, err)

				if tt.err != "" {
					require.Equal(t, 1, res.Code)
					require.Contains(t, res.Stderr, tt.err)
					return
				}
				require.Equal(t, 0, res.Code, res.Stderr)
			})
		})
	}
}
