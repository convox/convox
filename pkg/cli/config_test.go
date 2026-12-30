package cli_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/stretchr/testify/require"
)

func TestConfigSet(t *testing.T) {
	file := filepath.Join(t.TempDir(), "app.json")
	require.NoError(t, os.WriteFile(file, []byte("from file"), 0600))

	for name, tt := range map[string]struct {
		flags string
		stdin string
		want  string
	}{
		"value":                     {flags: "--value 'from flag'", want: "from flag"},
		"value with input":          {flags: "--value 'from flag'", stdin: "from input", want: "from flag"},
		"empty value with input":    {flags: "--value ''", stdin: "from input", want: "from input"},
		"empty value without input": {flags: "--value ''"},
		"file with input":           {flags: "--file " + file, stdin: "from input", want: "from file"},
		"file with value":           {flags: "--file " + file + " --value 'from flag'", want: "from file"},
	} {
		t.Run(name, func(t *testing.T) {
			testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
				i.On("AppConfigSet", "app1", "cfg1", base64.StdEncoding.EncodeToString([]byte(tt.want))).Return(nil).Once()

				res, err := testExecute(e, "config set cfg1 -a app1 "+tt.flags, strings.NewReader(tt.stdin))
				require.NoError(t, err)
				require.Equal(t, 0, res.Code, res.Stderr)
				res.RequireStdout(t, []string{"OK"})
			})
		})
	}
}
