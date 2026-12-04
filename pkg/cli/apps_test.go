package cli_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/convox/convox/pkg/cli"
	"github.com/convox/convox/pkg/common"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestApps(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		a1 := structs.Apps{
			*fxApp(),
			*fxAppGeneration1(),
			structs.App{
				Name:       "app2",
				Generation: "1",
				Status:     "creating",
			},
		}
		i.On("AppList").Return(a1, nil)

		res, err := testExecute(e, "apps", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"APP   STATUS    RELEASE",
			"app1  running   release1",
			"app1  running   release1",
			"app2  creating  ",
		})
	})
}

func TestAppsError(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppList").Return(nil, fmt.Errorf("err1"))

		res, err := testExecute(e, "apps", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: err1"})
		res.RequireStdout(t, []string{""})
	})
}

func TestAppsCancel(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		fxapp := fxApp()
		fxrelease := fxRelease()
		i.On("AppGet", "app1").Return(fxapp, nil).Twice()
		i.On("AppCancel", "app1").Return(nil)
		i.On("ReleaseGet", "app1", fxrelease.Id).Return(fxRelease(), nil)
		i.On("ReleaseCreate", fxapp.Name, structs.ReleaseCreateOptions{
			Build: &fxrelease.Build, Description: &fxrelease.Description, Env: &fxrelease.Env},
		).Return(nil, nil)

		res, err := testExecute(e, "apps cancel app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"Cancelling deployment of app1...", "Rewriting last active release...", "OK"})

		res, err = testExecute(e, "apps cancel -a app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"Cancelling deployment of app1...", "Rewriting last active release...", "OK"})
	})
}

func TestAppsCancelRestoredRelease(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		fxrelease := fxRelease()
		i.On("AppGet", "app1").Return(fxAppCancel("updating", "release2"), nil).Once()
		i.On("AppCancel", "app1").Return(nil)
		i.On("AppGet", "app1").Return(fxAppCancel("rollback", "release2"), nil).Once()
		i.On("AppGet", "app1").Return(fxAppCancel("rollback", "release1"), nil)
		i.On("ReleaseGet", "app1", "release1").Return(fxrelease, nil)
		i.On("ReleaseCreate", "app1", structs.ReleaseCreateOptions{
			Build: &fxrelease.Build, Description: &fxrelease.Description, Env: &fxrelease.Env},
		).Return(nil, nil)

		res, err := testExecute(e, "apps cancel app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"Cancelling deployment of app1...", "Rewriting last active release...", "OK"})
	})
}

func TestAppsCancelStaleRead(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		fxrelease := fxRelease()
		i.On("AppGet", "app1").Return(fxAppCancel("running", "release1"), nil).Once()
		i.On("AppCancel", "app1").Return(nil)
		i.On("AppGet", "app1").Return(fxAppCancel("rollback", "release2"), nil).Twice()
		i.On("AppGet", "app1").Return(fxAppCancel("running", "release1"), nil)
		i.On("ReleaseGet", "app1", "release1").Return(fxrelease, nil)
		i.On("ReleaseCreate", "app1", structs.ReleaseCreateOptions{
			Build: &fxrelease.Build, Description: &fxrelease.Description, Env: &fxrelease.Env},
		).Return(nil, nil)

		res, err := testExecute(e, "apps cancel app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"Cancelling deployment of app1...", "Rewriting last active release...", "OK"})
	})
}

func TestAppsCancelTransientRunning(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		fxrelease := fxRelease()
		i.On("AppGet", "app1").Return(fxAppCancel("updating", "release2"), nil).Once()
		i.On("AppCancel", "app1").Return(nil)
		i.On("AppGet", "app1").Return(fxAppCancel("running", "release2"), nil).Once()
		i.On("AppGet", "app1").Return(fxAppCancel("rollback", "release1"), nil)
		i.On("ReleaseGet", "app1", "release1").Return(fxrelease, nil)
		i.On("ReleaseCreate", "app1", structs.ReleaseCreateOptions{
			Build: &fxrelease.Build, Description: &fxrelease.Description, Env: &fxrelease.Env},
		).Return(nil, nil)

		res, err := testExecute(e, "apps cancel app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"Cancelling deployment of app1...", "Rewriting last active release...", "OK"})
	})
}

func TestAppsCancelFirstDeploy(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppGet", "app1").Return(fxAppCancel("updating", "release1"), nil).Once()
		i.On("AppCancel", "app1").Return(nil)
		i.On("AppGet", "app1").Return(fxAppCancel("rollback", ""), nil)

		res, err := testExecute(e, "apps cancel app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"Cancelling deployment of app1...", "Rewriting last active release...", "OK"})
	})
}

func fxAppCancel(status, release string) *structs.App {
	return &structs.App{Name: "app1", Generation: "3", Release: release, Status: status}
}

func TestAppsCancelError(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppGet", "app1").Return(fxApp(), nil)
		i.On("AppCancel", "app1").Return(fmt.Errorf("err1"))

		res, err := testExecute(e, "apps cancel app1", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: err1"})
		res.RequireStdout(t, []string{"Cancelling deployment of app1..."})
	})
}

func TestAppsCreate(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		opts := structs.AppCreateOptions{}
		i.On("AppCreate", "app1", opts).Return(fxApp(), nil)
		i.On("AppGet", "app1").Return(fxApp(), nil)

		res, err := testExecute(e, "apps create app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Creating app1... OK",
		})
	})
}

func TestAppsCreateError(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		opts := structs.AppCreateOptions{}
		i.On("AppCreate", "app1", opts).Return(nil, fmt.Errorf("err1"))

		res, err := testExecute(e, "apps create app1", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: err1"})
		res.RequireStdout(t, []string{"Creating app1... "})
	})
}

func TestAppsCreateGeneration1(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		opts := structs.AppCreateOptions{
			Generation: options.String("1"),
		}
		i.On("AppCreate", "app1", opts).Return(fxApp(), nil)
		i.On("AppGet", "app1").Return(fxApp(), nil)

		res, err := testExecute(e, "apps create app1 -g 1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Creating app1... OK",
		})
	})
}

func TestAppsDelete(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppDelete", "app1").Return(nil)
		i.On("AppGet", "app1").Return(&structs.App{Status: "deleting"}, nil).Twice()
		i.On("AppGet", "app1").Return(nil, fmt.Errorf("no such app: app1"))

		res, err := testExecute(e, "apps delete app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Deleting app1... OK",
		})
	})
}

func TestAppsDeleteError(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppDelete", "app1").Return(fmt.Errorf("err1"))

		res, err := testExecute(e, "apps delete app1", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: err1"})
		res.RequireStdout(t, []string{"Deleting app1... "})
	})
}

func TestAppsExport(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		a := fxApp()
		a.Parameters = map[string]string{
			"ParamFoo":                              "value1",
			"ParamOther":                            "value2",
			"Rack":                                  "rack0",
			"LogBucket":                             "bucket0",
			"ResourcePassword":                      "password0",
			"ParamPassword":                         "password1",
			"Release":                               "RAPP0",
			"Subnets":                               "subnet-0",
			"SubnetsPrivate":                        "subnet-1",
			"ELBLogBucket":                          "bucket1",
			"LogDriver":                             "Syslog",
			"SyslogDestination":                     "tcp+tls://logs.example.org:1234",
			"SyslogFormat":                          "rfc3164",
			"Private":                               "Yes",
			"PlaceLambdaInVpc":                      "Yes",
			"EnableContainerReadonlyRootFilesystem": "Yes",
			"ECSExec":                               "Yes",
		}
		i.On("SystemGet").Return(&structs.System{Version: "3.26.1"}, nil)
		i.On("AppGet", "app1").Return(a, nil)
		i.On("ReleaseGet", "app1", "release1").Return(fxRelease(), nil)
		bdata, err := os.ReadFile("testdata/build.tgz")
		require.NoError(t, err)
		i.On("BuildExport", "app1", "build1", mock.Anything).Return(nil).Run(func(args mock.Arguments) {
			args.Get(2).(io.Writer).Write(bdata) //nolint:errcheck // mock type assertion
		})
		i.On("ResourceList", "app1").Return(structs.Resources{*fxResource()}, nil)
		rdata, err := os.ReadFile("testdata/resource.export")
		require.NoError(t, err)
		i.On("ResourceExport", "app1", "resource1").Return(io.NopCloser(bytes.NewReader(rdata)), nil)

		tmp, err := os.MkdirTemp("", "")
		require.NoError(t, err)
		defer os.RemoveAll(tmp)

		res, err := testExecute(e, fmt.Sprintf("apps export -a app1 -f %s/app.tgz", tmp), nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Exporting app app1... OK",
			"Exporting env... OK",
			"Exporting build build1... OK",
			"Exporting resource resource1... OK",
			"Packaging export... OK",
		})

		fd, err := os.Open(filepath.Join(tmp, "app.tgz"))
		require.NoError(t, err)
		defer fd.Close()

		gz, err := gzip.NewReader(fd)
		require.NoError(t, err)

		err = common.Unarchive(gz, tmp)
		require.NoError(t, err)

		data, err := os.ReadFile(filepath.Join(tmp, "app.json"))
		require.NoError(t, err)
		require.Equal(t, "{\"generation\":\"2\",\"locked\":false,\"name\":\"app1\",\"release\":\"release1\",\"router\":\"\",\"status\":\"running\",\"parameters\":{\"ParamFoo\":\"value1\",\"ParamOther\":\"value2\"}}", string(data))

		data, err = os.ReadFile(filepath.Join(tmp, "env"))
		require.NoError(t, err)
		require.Equal(t, "FOO=bar\nBAZ=quux", string(data))

		data, err = os.ReadFile(filepath.Join(tmp, "build.tgz"))
		require.NoError(t, err)
		require.Equal(t, bdata, data)
	})
}

func TestAppsExportV2Rack(t *testing.T) {
	for name, tc := range map[string]struct {
		resources structs.Resources
		err       error
		stderr    string
	}{
		"resources":  {structs.Resources{*fxResource()}, nil, "WARNING: resource data is not exported from V2 racks"},
		"list error": {nil, fmt.Errorf("no release for app: app1"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("SystemGet").Return(fxSystem(), nil)
				i.On("AppGet", "app1").Return(&structs.App{Name: "app1", Generation: "2", Status: "running"}, nil)
				i.On("ResourceList", "app1").Return(tc.resources, tc.err)

				tmp := t.TempDir()

				res, err := testExecute(e, fmt.Sprintf("apps export -a app1 -f %s/app.tgz", tmp), nil)
				require.NoError(t, err)
				require.Equal(t, 0, res.Code)
				res.RequireStderr(t, []string{tc.stderr})
				res.RequireStdout(t, []string{
					"Exporting app app1... OK",
					"Packaging export... OK",
				})
				i.AssertNotCalled(t, "ResourceExport", mock.Anything, mock.Anything)

				_, err = os.Stat(filepath.Join(tmp, "app.tgz"))
				require.NoError(t, err)
			})
		})
	}
}

func TestAppsExportV3Resources(t *testing.T) {
	for name, tc := range map[string]struct {
		harness func(*testing.T, func(*cli.Engine, *mocksdk.Interface))
		system  *structs.System
		err     error
	}{
		"dev rack":     {testClient, &structs.System{Version: "dev"}, nil},
		"system error": {testClient, nil, fmt.Errorf("forbidden")},
		"machine":      {testMachine, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			tc.harness(t, func(e *cli.Engine, i *mocksdk.Interface) {
				if tc.system != nil || tc.err != nil {
					i.On("SystemGet").Return(tc.system, tc.err)
				}
				i.On("AppGet", "app1").Return(&structs.App{Name: "app1", Generation: "2", Status: "running"}, nil)
				i.On("ResourceList", "app1").Return(structs.Resources{*fxResource()}, nil)
				i.On("ResourceExport", "app1", "resource1").Return(io.NopCloser(bytes.NewBufferString("resourcedata")), nil)

				tmp := t.TempDir()

				res, err := testExecute(e, fmt.Sprintf("apps export -a app1 -f %s/app.tgz", tmp), nil)
				require.NoError(t, err)
				require.Equal(t, 0, res.Code)
				res.RequireStderr(t, []string{""})
				res.RequireStdout(t, []string{
					"Exporting app app1... OK",
					"Exporting resource resource1... OK",
					"Packaging export... OK",
				})
			})
		})
	}
}

func TestAppsImport(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppCreate", "app1", structs.AppCreateOptions{Generation: options.String("2")}).Return(fxApp(), nil)
		i.On("AppGet", "app1").Return(&structs.App{Status: "creating"}, nil).Twice()
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()
		bdata, err := os.ReadFile("testdata/build.tgz")
		require.NoError(t, err)
		i.On("BuildImport", "app1", mock.Anything).Return(fxBuild(), nil).Run(func(args mock.Arguments) {
			rdata, err := io.ReadAll(args.Get(1).(io.Reader)) //nolint:errcheck // mock type assertion
			require.NoError(t, err)
			require.Equal(t, bdata, rdata)
		})
		i.On("ReleaseCreate", "app1", structs.ReleaseCreateOptions{Env: options.String("ALPHA=one\nBRAVO=two\n")}).Return(fxRelease(), nil)
		i.On("ReleasePromote", "app1", "release1", structs.ReleasePromoteOptions{}).Return(nil)
		i.On("ResourceImport", "app1", "resource1", mock.Anything).Return(nil).Run(func(args mock.Arguments) {
			rdata, err := io.ReadAll(args.Get(2).(io.Reader)) //nolint:errcheck // mock type assertion
			require.NoError(t, err)
			require.Equal(t, "resourcedata\n", string(rdata))
		})
		i.On("AppGet", "app1").Return(&structs.App{Status: "creating"}, nil).Twice()
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()
		i.On("AppUpdate", "app1", structs.AppUpdateOptions{Parameters: map[string]string{"Foo": "bar", "Baz": "qux"}}).Return(nil)
		i.On("AppGet", "app1").Return(&structs.App{Status: "creating"}, nil).Twice()
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()

		res, err := testExecute(e, "apps import -a app1 -f testdata/app.tgz", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Creating app app1... OK",
			"Importing build... OK, release1",
			"Importing env... OK, release1",
			"Promoting release1... OK",
			"Importing resource resource1... OK",
			"Updating parameters... OK",
		})
	})
}

func TestAppsImportNoBuild(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppCreate", "app1", structs.AppCreateOptions{Generation: options.String("2")}).Return(fxApp(), nil)
		i.On("AppGet", "app1").Return(&structs.App{Status: "creating"}, nil).Twice()
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()
		i.On("AppUpdate", "app1", structs.AppUpdateOptions{Parameters: map[string]string{"Foo": "bar", "Baz": "qux"}}).Return(nil)
		i.On("AppGet", "app1").Return(&structs.App{Status: "creating"}, nil).Twice()
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()

		res, err := testExecute(e, "apps import -a app1 -f testdata/app.nobuild.tgz", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Creating app app1... OK",
			"Updating parameters... OK",
		})
	})
}

func TestAppsImportNoParams(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppCreate", "app1", structs.AppCreateOptions{Generation: options.String("2")}).Return(fxApp(), nil)
		i.On("AppGet", "app1").Return(&structs.App{Status: "creating"}, nil).Twice()
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()
		bdata, err := os.ReadFile("testdata/build.tgz")
		require.NoError(t, err)
		i.On("BuildImport", "app1", mock.Anything).Return(fxBuild(), nil).Run(func(args mock.Arguments) {
			rdata, err := io.ReadAll(args.Get(1).(io.Reader)) //nolint:errcheck // mock type assertion
			require.NoError(t, err)
			require.Equal(t, bdata, rdata)
		})
		i.On("ReleaseCreate", "app1", structs.ReleaseCreateOptions{Env: options.String("ALPHA=one\nBRAVO=two\n")}).Return(fxRelease(), nil)
		i.On("ReleasePromote", "app1", "release1", structs.ReleasePromoteOptions{}).Return(nil)
		i.On("AppGet", "app1").Return(&structs.App{Status: "creating"}, nil).Twice()
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()

		res, err := testExecute(e, "apps import -a app1 -f testdata/app.noparams.tgz", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Creating app app1... OK",
			"Importing build... OK, release1",
			"Importing env... OK, release1",
			"Promoting release1... OK",
		})
	})
}

func TestAppsImportSameParams(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppCreate", "app1", structs.AppCreateOptions{Generation: options.String("2")}).Return(fxApp(), nil)
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()
		bdata, err := os.ReadFile("testdata/build.tgz")
		require.NoError(t, err)
		i.On("BuildImport", "app1", mock.Anything).Return(fxBuild(), nil).Run(func(args mock.Arguments) {
			rdata, err := io.ReadAll(args.Get(1).(io.Reader)) //nolint:errcheck // mock type assertion
			require.NoError(t, err)
			require.Equal(t, bdata, rdata)
		})
		i.On("ReleaseCreate", "app1", structs.ReleaseCreateOptions{Env: options.String("ALPHA=one\nBRAVO=two\n")}).Return(fxRelease(), nil)
		i.On("ReleasePromote", "app1", "release1", structs.ReleasePromoteOptions{}).Return(nil)
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()
		i.On("AppGet", "app1").Return(fxApp(), nil).Once()

		res, err := testExecute(e, "apps import -a app1 -f testdata/app.sameparams.tgz", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Creating app app1... OK",
			"Importing build... OK, release1",
			"Importing env... OK, release1",
			"Promoting release1... OK",
		})
	})
}
func TestAppsImportNoResources(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppCreate", "app1", structs.AppCreateOptions{Generation: options.String("2")}).Return(fxApp(), nil)
		i.On("AppGet", "app1").Return(&structs.App{Status: "creating"}, nil).Twice()
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()
		bdata, err := os.ReadFile("testdata/build.tgz")
		require.NoError(t, err)
		i.On("BuildImport", "app1", mock.Anything).Return(fxBuild(), nil).Run(func(args mock.Arguments) {
			rdata, err := io.ReadAll(args.Get(1).(io.Reader)) //nolint:errcheck // mock type assertion
			require.NoError(t, err)
			require.Equal(t, bdata, rdata)
		})
		i.On("ReleaseCreate", "app1", structs.ReleaseCreateOptions{Env: options.String("ALPHA=one\nBRAVO=two\n")}).Return(fxRelease(), nil)
		i.On("ReleasePromote", "app1", "release1", structs.ReleasePromoteOptions{}).Return(nil)
		i.On("AppGet", "app1").Return(&structs.App{Status: "creating"}, nil).Twice()
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()
		i.On("AppUpdate", "app1", structs.AppUpdateOptions{Parameters: map[string]string{"Foo": "bar", "Baz": "qux"}}).Return(nil)
		i.On("AppGet", "app1").Return(&structs.App{Status: "creating"}, nil).Twice()
		i.On("AppGet", "app1").Return(fxApp(), nil).Twice()

		res, err := testExecute(e, "apps import -a app1 -f testdata/app.noresources.tgz", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Creating app app1... OK",
			"Importing build... OK, release1",
			"Importing env... OK, release1",
			"Promoting release1... OK",
			"Updating parameters... OK",
		})
	})
}

func TestAppsImportRackParams(t *testing.T) {
	rackParams := map[string]string{
		"Rack":                                  "rack0",
		"LogBucket":                             "bucket0",
		"ResourcePassword":                      "password0",
		"ParamPassword":                         "password1",
		"Release":                               "RAPP0",
		"Subnets":                               "subnet-0",
		"SubnetsPrivate":                        "subnet-1",
		"ELBLogBucket":                          "bucket1",
		"LogDriver":                             "Syslog",
		"SyslogDestination":                     "tcp+tls://logs.example.org:1234",
		"SyslogFormat":                          "rfc3164",
		"Private":                               "Yes",
		"PlaceLambdaInVpc":                      "Yes",
		"EnableContainerReadonlyRootFilesystem": "Yes",
		"ECSExec":                               "Yes",
	}

	for name, tc := range map[string]struct {
		generation string
		params     map[string]string
		update     map[string]string
		gets       int
		stdout     []string
	}{
		"rack params only":   {"2", nil, nil, 2, []string{"Creating app app1... OK"}},
		"same params":        {"2", map[string]string{"ParamFoo": "value1"}, nil, 3, []string{"Creating app app1... OK"}},
		"changed params":     {"2", map[string]string{"ParamFoo": "changed"}, map[string]string{"ParamFoo": "changed"}, 5, []string{"Creating app app1... OK", "Updating parameters... OK"}},
		"gen1 keeps Private": {"1", nil, map[string]string{"Private": "Yes"}, 5, []string{"Creating app app1... OK", "Updating parameters... OK"}},
	} {
		t.Run(name, func(t *testing.T) {
			testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
				params := map[string]string{}
				for k, v := range rackParams {
					params[k] = v
				}
				for k, v := range tc.params {
					params[k] = v
				}

				dir := t.TempDir()
				data, err := json.Marshal(structs.App{Generation: tc.generation, Parameters: params})
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(filepath.Join(dir, "app.json"), data, 0600))
				tgz, err := common.Tarball(dir)
				require.NoError(t, err)
				file := filepath.Join(t.TempDir(), "app.tgz")
				require.NoError(t, os.WriteFile(file, tgz, 0600))

				i.On("AppCreate", "app1", structs.AppCreateOptions{Generation: options.String(tc.generation)}).Return(fxApp(), nil)
				i.On("AppGet", "app1").Return(fxApp(), nil).Times(tc.gets)
				if tc.update != nil {
					i.On("AppUpdate", "app1", structs.AppUpdateOptions{Parameters: tc.update}).Return(nil)
				}

				res, err := testExecute(e, fmt.Sprintf("apps import -a app1 -f %s", file), nil)
				require.NoError(t, err)
				require.Equal(t, 0, res.Code)
				res.RequireStderr(t, []string{""})
				res.RequireStdout(t, tc.stdout)
			})
		})
	}
}

func TestAppsInfo(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppGet", "app1").Return(fxAppRouter(), nil)

		res, err := testExecute(e, "apps info app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Name        app1",
			"Status      running",
			"Generation  2",
			"Locked      false",
			"Release     release1",
			"Router      router1",
		})

		res, err = testExecute(e, "apps info -a app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Name        app1",
			"Status      running",
			"Generation  2",
			"Locked      false",
			"Release     release1",
			"Router      router1",
		})
	})
}

func TestAppsInfoRouter(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppGet", "app1").Return(fxApp(), nil)

		res, err := testExecute(e, "apps info app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Name        app1",
			"Status      running",
			"Generation  2",
			"Locked      false",
			"Release     release1",
		})

		res, err = testExecute(e, "apps info -a app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Name        app1",
			"Status      running",
			"Generation  2",
			"Locked      false",
			"Release     release1",
		})
	})
}

func TestAppsInfoError(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppGet", "app1").Return(nil, fmt.Errorf("err1"))

		res, err := testExecute(e, "apps info app1", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: err1"})
		res.RequireStdout(t, []string{""})
	})

}

func TestAppsParams(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemGet").Return(fxSystem(), nil)
		i.On("AppGet", "app1").Return(fxApp(), nil)

		res, err := testExecute(e, "apps params app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"ParamFoo       value1",
			"ParamOther     value2",
			"ParamPassword  ****",
		})

		res, err = testExecute(e, "apps params -a app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"ParamFoo       value1",
			"ParamOther     value2",
			"ParamPassword  ****",
		})
	})
}

func TestAppsParamsError(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemGet").Return(fxSystem(), nil)
		i.On("AppGet", "app1").Return(nil, fmt.Errorf("err1"))

		res, err := testExecute(e, "apps params app1", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: err1"})
		res.RequireStdout(t, []string{""})
	})
}

func TestAppsParamsClassic(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemGet").Return(fxSystemClassic(), nil)
		i.On("AppParametersGet", "app1").Return(fxParameters(), nil)

		res, err := testExecute(e, "apps params app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"ParamFoo       value1",
			"ParamOther     value2",
			"ParamPassword  ****",
		})
	})
}

func TestAppsParamsSet(t *testing.T) {
	testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemGet").Return(fxSystem(), nil)
		opts := structs.AppUpdateOptions{
			Parameters: map[string]string{
				"Foo": "bar",
				"Baz": "qux",
			},
		}
		i.On("AppUpdate", "app1", opts).Return(nil)
		i.On("AppGet", "app1").Return(fxAppUpdating(), nil).Twice()
		i.On("AppGet", "app1").Return(fxAppParameters(), nil)
		i.On("AppLogs", "app1", mock.Anything).Return(testLogs(fxLogsSystem()), nil)

		res, err := testExecute(e, "apps params set Foo=bar Baz=qux -a app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Updating parameters... ",
			"TIME system/aws/component log1",
			"TIME system/aws/component log2",
			"OK",
		})
	})
}

func TestAppsParamsSetError(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemGet").Return(fxSystem(), nil)
		opts := structs.AppUpdateOptions{
			Parameters: map[string]string{
				"Foo": "bar",
				"Baz": "qux",
			},
		}
		i.On("AppUpdate", "app1", opts).Return(fmt.Errorf("err1"))

		res, err := testExecute(e, "apps params set Foo=bar Baz=qux -a app1", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: err1"})
		res.RequireStdout(t, []string{"Updating parameters... "})
	})
}

func TestAppsParamsSetClassic(t *testing.T) {
	testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemGet").Return(fxSystemClassic(), nil)
		i.On("AppParametersSet", "app1", map[string]string{"Foo": "bar", "Baz": "qux"}).Return(nil)
		i.On("AppGet", "app1").Return(fxAppUpdating(), nil).Twice()
		i.On("AppGet", "app1").Return(fxAppParameters(), nil)
		i.On("AppLogs", "app1", mock.Anything).Return(testLogs(fxLogsSystem()), nil)

		res, err := testExecute(e, "apps params set Foo=bar Baz=qux -a app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{
			"Updating parameters... ",
			"TIME system/aws/component log1",
			"TIME system/aws/component log2",
			"OK",
		})
	})
}

func TestAppsParamsSetTags(t *testing.T) {
	tests := []struct {
		name     string
		args     string
		params   map[string]string
		rack     string
		version  string
		readback map[string]string
		code     int
	}{
		{
			name:     "subset",
			args:     "Tags=Team=web",
			params:   map[string]string{"Tags": "Team=web"},
			readback: map[string]string{"Tags": "CostCenter=abc,Team=web"},
		},
		{
			name:     "rack equal",
			args:     "Tags=CostCenter=R",
			params:   map[string]string{"Tags": "CostCenter=R"},
			rack:     "System=convox,Type=rack,CostCenter=R",
			readback: map[string]string{},
		},
		{
			name:     "wrong value",
			args:     "Tags=A=1,B=2",
			params:   map[string]string{"Tags": "A=1,B=2"},
			readback: map[string]string{"Tags": "A=1,B=3"},
			code:     1,
		},
		{
			name:     "present but different with rack match",
			args:     "Tags=CostCenter=R",
			params:   map[string]string{"Tags": "CostCenter=R"},
			rack:     "CostCenter=R",
			readback: map[string]string{"Tags": "CostCenter=X"},
			code:     1,
		},
		{
			name:     "below floor",
			args:     "Tags=CostCenter=R Foo=bar",
			params:   map[string]string{"Tags": "CostCenter=R", "Foo": "bar"},
			rack:     "CostCenter=R",
			version:  "20260929232050",
			readback: map[string]string{"Foo": "bar"},
			code:     1,
		},
		{
			name:     "other param differs",
			args:     "Tags=A=1 Foo=bar",
			params:   map[string]string{"Tags": "A=1", "Foo": "bar"},
			readback: map[string]string{"Tags": "A=1", "Foo": "baz"},
			code:     1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testClientWait(t, 50*time.Millisecond, func(e *cli.Engine, i *mocksdk.Interface) {
				s := fxSystem()
				s.Parameters["Tags"] = tt.rack
				if tt.version != "" {
					s.Version = tt.version
				}

				i.On("SystemGet").Return(s, nil)
				i.On("AppUpdate", "app1", structs.AppUpdateOptions{Parameters: tt.params}).Return(nil)
				i.On("AppGet", "app1").Return(fxAppUpdating(), nil).Twice()
				i.On("AppGet", "app1").Return(&structs.App{Name: "app1", Status: "running", Parameters: tt.readback}, nil)
				i.On("AppLogs", "app1", mock.Anything).Return(testLogs(fxLogsSystem()), nil)

				stdout := []string{"Updating parameters... ", "TIME system/aws/component log1", "TIME system/aws/component log2"}
				stderr := "ERROR: failed to set params"
				if tt.code == 0 {
					stdout = append(stdout, "OK")
					stderr = ""
				}

				res, err := testExecute(e, fmt.Sprintf("apps params set %s -a app1", tt.args), nil)
				require.NoError(t, err)
				require.Equal(t, tt.code, res.Code)
				res.RequireStderr(t, []string{stderr})
				res.RequireStdout(t, stdout)
			})
		})
	}
}

func TestAppsExportResourceError(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemGet").Return(&structs.System{Version: "3.26.1"}, nil)
		i.On("AppGet", "app1").Return(&structs.App{Name: "app1", Generation: "2", Status: "running"}, nil)
		i.On("ResourceList", "app1").Return(structs.Resources{*fxResource()}, nil)
		i.On("ResourceExport", "app1", "resource1").Return(io.NopCloser(bytes.NewReader([]byte("ERROR: could not export: exit status 2\n"))), nil)

		res, err := testExecute(e, fmt.Sprintf("apps export -a app1 -f %s", filepath.Join(t.TempDir(), "app.tgz")), nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: could not export: exit status 2"})
		res.RequireStdout(t, []string{
			"Exporting app app1... OK",
			"Exporting resource resource1... ",
		})
	})
}
