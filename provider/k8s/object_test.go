package k8s_test

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	"github.com/stretchr/testify/require"
)

func TestObjectStorageContained(t *testing.T) {
	p := &k8s.Provider{Storage: t.TempDir()}

	_, err := p.ObjectStore("app1", "build/B1/logs", strings.NewReader("logs"), structs.ObjectStoreOptions{})
	require.NoError(t, err)

	r, err := p.ObjectFetch("app1", "/build/B1/logs")
	require.NoError(t, err)
	data, err := io.ReadAll(r)
	require.NoError(t, err)
	require.NoError(t, r.Close())
	require.Equal(t, "logs", string(data))

	require.NoError(t, os.WriteFile(filepath.Join(p.Storage, "secret"), []byte("secret"), 0600))
	require.NoError(t, os.MkdirAll(filepath.Join(p.Storage, "objectsX"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(p.Storage, "objectsX", "f"), []byte("secret"), 0600))

	tests := []struct {
		App string
		Key string
	}{
		{App: "..", Key: "/secret"},
		{App: "app1", Key: "/../../secret"},
		{App: "", Key: "/../objectsX/f"},
		{App: "", Key: ""},
	}

	for _, test := range tests {
		_, err := p.ObjectFetch(test.App, test.Key)
		require.EqualError(t, err, "invalid object key: "+test.Key, "app=%q key=%q", test.App, test.Key)
	}
}

func TestObjectStoreKeepsObjectOnFailedUpload(t *testing.T) {
	p := &k8s.Provider{Storage: t.TempDir()}

	stored := func() string {
		r, err := p.ObjectFetch("app1", "data.tgz")
		require.NoError(t, err)
		defer r.Close()
		data, err := io.ReadAll(r)
		require.NoError(t, err)
		return string(data)
	}

	for _, data := range []string{"first version", "second"} {
		_, err := p.ObjectStore("app1", "data.tgz", strings.NewReader(data), structs.ObjectStoreOptions{})
		require.NoError(t, err)
		require.Equal(t, data, stored())
	}

	cut := io.MultiReader(strings.NewReader("th"), iotest.ErrReader(io.ErrUnexpectedEOF))
	_, err := p.ObjectStore("app1", "data.tgz", cut, structs.ObjectStoreOptions{})
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Equal(t, "second", stored())

	entries, err := os.ReadDir(p.Storage)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "objects", entries[0].Name())
}
