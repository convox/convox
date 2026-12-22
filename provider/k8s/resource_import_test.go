package k8s

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
)

var importDump = bytes.Repeat([]byte("insert into t values (1);\n"), 100000)

func testResourceImport(t *testing.T, script string, fn func(t *testing.T, dir, args string, run func(io.Reader) error)) {
	tests := []struct {
		args    string
		command string
		run     func(*structs.Resource, io.Reader) error
		url     string
	}{
		{"-h db -P 3306 -u app -ppw -D app", "mysql", resourceImportMysql, "mysql://app:pw@db:3306/app"},
		{"postgres://app:pw@db:5432/app", "psql", resourceImportPostgres, "postgres://app:pw@db:5432/app"},
	}

	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			dir := t.TempDir()
			data := "#!/bin/sh\ncd " + dir + "\necho \"$@\" > args\n" + script
			require.NoError(t, os.WriteFile(filepath.Join(dir, tt.command), []byte(data), 0700)) //nolint:gosec // the script has to be executable

			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			t.Setenv("TMPDIR", t.TempDir())

			fn(t, dir, tt.args, func(r io.Reader) error {
				return tt.run(&structs.Resource{Url: tt.url}, r)
			})
		})
	}
}

func TestResourceImport(t *testing.T) {
	testResourceImport(t, "ls -A $TMPDIR > tmp\ncat > stdin\n", func(t *testing.T, dir, args string, run func(io.Reader) error) {
		for _, dump := range [][]byte{{}, importDump} {
			require.NoError(t, run(bytes.NewReader(dump)))

			for name, want := range map[string]string{"args": args + "\n", "stdin": string(dump), "tmp": ""} {
				got, err := os.ReadFile(filepath.Join(dir, name))
				require.NoError(t, err)
				require.True(t, want == string(got), name)
			}
		}
	})
}

func TestResourceImportClientFails(t *testing.T) {
	testResourceImport(t, "exit 1\n", func(t *testing.T, _, _ string, run func(io.Reader) error) {
		require.EqualError(t, run(bytes.NewReader(importDump)), "ERROR: import failed")
	})
}

func TestResourceImportUploadCut(t *testing.T) {
	testResourceImport(t, "", func(t *testing.T, dir, _ string, run func(io.Reader) error) {
		err := run(io.MultiReader(bytes.NewReader(importDump), iotest.ErrReader(io.ErrUnexpectedEOF)))
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
		require.ErrorContains(t, err, "nothing was imported")
		require.NoFileExists(t, filepath.Join(dir, "args"))
	})
}

func TestResourceImportTempDirMissing(t *testing.T) {
	testResourceImport(t, "", func(t *testing.T, dir, _ string, run func(io.Reader) error) {
		t.Setenv("TMPDIR", filepath.Join(dir, "missing"))

		err := run(strings.NewReader("select 1;\n"))
		require.ErrorIs(t, err, os.ErrNotExist)
		require.ErrorContains(t, err, "nothing was imported")
		require.NoFileExists(t, filepath.Join(dir, "args"))
	})
}
