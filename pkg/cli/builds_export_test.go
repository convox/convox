package cli_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/stdapi"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const oldRackCopyFailure = "\x1f\x8b\x08\x00\x00\x00\x00\x00\x00\xffexit status 1\n"

func testBuildArchive(t *testing.T, size int) []byte {
	image := make([]byte, size)
	_, err := rand.Read(image)
	require.NoError(t, err)

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	require.NoError(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "build.json", Mode: 0600, Size: 13}))
	_, err = tw.Write([]byte(`{"id":"B1"}` + "\n\n"))
	require.NoError(t, err)
	require.NoError(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: "", Mode: 0700}))
	require.NoError(t, tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "web.B1.tar", Mode: 0600, Size: int64(size)}))
	_, err = tw.Write(image)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())

	return buf.Bytes()
}

func writeBuildExport(data []byte) func(string, string, io.Writer) error {
	return func(_, _ string, w io.Writer) error {
		_, err := w.Write(data)
		return err
	}
}

func TestBuildsExportValid(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		data := testBuildArchive(t, 128*1024)
		i.On("BuildExport", "app1", "build1", mock.Anything).Return(writeBuildExport(data)).Twice()

		file := filepath.Join(t.TempDir(), "export.tgz")

		res, err := testExecute(e, fmt.Sprintf("builds export build1 -a app1 -f %s", file), nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{""})
		res.RequireStdout(t, []string{"Exporting build... OK"})

		written, err := os.ReadFile(file)
		require.NoError(t, err)
		require.Equal(t, data, written)

		res, err = testExecute(e, "builds export build1 -a app1", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code)
		res.RequireStderr(t, []string{"Exporting build... OK"})
		require.Equal(t, data, []byte(res.Stdout))
	})
}

func TestBuildsExportInvalid(t *testing.T) {
	valid := testBuildArchive(t, 1024)

	for name, tc := range map[string]struct {
		stream string
		msg    string
	}{
		"old rack copy failure": {oldRackCopyFailure, "flate: corrupt input"},
		"truncated":             {string(valid[:len(valid)-4]), "unexpected EOF"},
		"trailing error text":   {string(valid) + "exit status 1\n", "gzip: invalid header"},
		"empty":                 {"", "EOF"},
	} {
		t.Run(name, func(t *testing.T) {
			testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("BuildExport", "app1", "build1", mock.Anything).Return(writeBuildExport([]byte(tc.stream)))

				file := filepath.Join(t.TempDir(), "export.tgz")

				res, err := testExecute(e, fmt.Sprintf("builds export build1 -a app1 -f %s", file), nil)
				require.NoError(t, err)
				require.Equal(t, 1, res.Code)
				require.True(t, strings.HasPrefix(res.Stderr, "ERROR: invalid build export: "+tc.msg), res.Stderr)
				res.RequireStdout(t, []string{"Exporting build... "})

				_, err = os.Stat(file)
				require.True(t, os.IsNotExist(err))
			})
		})
	}
}

func TestBuildsExportInvalidRealClient(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		data := testBuildArchive(t, 1024*1024)
		data[10] = 0x07

		testRealRack(t, func(s *stdapi.Server) {
			s.Route("GET", "/apps/{app}/builds/{id}.tgz", func(c *stdapi.Context) error {
				_, err := c.Write(data)
				return err
			})
		})

		res, err := testExecute(e, fmt.Sprintf("builds export build1 -a app1 -f %s", filepath.Join(t.TempDir(), "export.tgz")), nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		require.True(t, strings.HasPrefix(res.Stderr, "ERROR: invalid build export: flate: corrupt input"), res.Stderr)
	})
}

func TestBuildsExportInvalidStdout(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("BuildExport", "app1", "build1", mock.Anything).Return(writeBuildExport([]byte(oldRackCopyFailure)))

		res, err := testExecute(e, "builds export build1 -a app1", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		require.True(t, strings.HasPrefix(res.Stderr, "Exporting build... ERROR: invalid build export: flate: corrupt input"), res.Stderr)
	})
}

func TestAppsExportBuildInvalid(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("AppGet", "app1").Return(fxApp(), nil)
		i.On("ReleaseGet", "app1", "release1").Return(fxRelease(), nil)
		i.On("BuildExport", "app1", "build1", mock.Anything).Return(writeBuildExport([]byte(oldRackCopyFailure)))

		res, err := testExecute(e, fmt.Sprintf("apps export -a app1 -f %s", filepath.Join(t.TempDir(), "app.tgz")), nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		require.True(t, strings.HasPrefix(res.Stderr, "ERROR: invalid build export: flate: corrupt input"), res.Stderr)
		res.RequireStdout(t, []string{
			"Exporting app app1... OK",
			"Exporting env... OK",
			"Exporting build build1... ",
		})
	})
}
