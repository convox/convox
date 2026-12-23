package api_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/convox/convox/pkg/api"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/logger"
	"github.com/convox/stdsdk"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// testServerNoRecover leaves Recover unset, as cmd/api does: with it set, stdapi swallows an abort.
func testServerNoRecover(t *testing.T, fn func(*stdsdk.Client, *structs.MockProvider, *bytes.Buffer)) {
	p := &structs.MockProvider{}
	p.On("Initialize", mock.Anything).Return(nil)
	p.On("Start").Return(nil)
	p.On("SystemJwtSignKey").Return("test", nil)

	var log bytes.Buffer

	s := api.NewWithProvider(p)
	s.Logger = logger.NewWriter("ns=api", &log)

	ht := httptest.NewServer(s)
	defer ht.Close()

	c, err := stdsdk.New(ht.URL)
	require.NoError(t, err)

	fn(c, p, &log)

	p.AssertExpectations(t)
}

func startResponse(t *testing.T, v interface{}, data string) {
	require.Implements(t, (*http.Flusher)(nil), v)
	w, ok := v.(http.ResponseWriter)
	require.True(t, ok)

	w.WriteHeader(http.StatusOK)
	_, err := w.Write([]byte(data))
	require.NoError(t, err)
}

func TestBuildExportStarted(t *testing.T) {
	for _, exportErr := range []error{nil, errors.New("copy failed")} {
		testServerNoRecover(t, func(c *stdsdk.Client, p *structs.MockProvider, log *bytes.Buffer) {
			p.On("WithContext", mock.Anything).Return(p)
			p.On("BuildExport", "app1", "build1", mock.Anything).Return(exportErr).Run(func(args mock.Arguments) {
				startResponse(t, args.Get(2), "data")
			})

			res, err := c.GetStream("/apps/app1/builds/build1.tgz", stdsdk.RequestOptions{})
			require.NoError(t, err)
			defer res.Body.Close()

			data, err := io.ReadAll(res.Body)
			require.Equal(t, "data", string(data))

			if exportErr == nil {
				require.NoError(t, err)
				return
			}

			require.ErrorIs(t, err, io.ErrUnexpectedEOF)
			require.Contains(t, log.String(), `at=BuildExport`)
			require.Contains(t, log.String(), `error="copy failed"`)
		})
	}
}

func TestBuildImportStarted(t *testing.T) {
	for _, importErr := range []error{nil, errors.New("push failed")} {
		testServerNoRecover(t, func(c *stdsdk.Client, p *structs.MockProvider, log *bytes.Buffer) {
			b1 := fxBuild

			p.On("WithContext", mock.Anything).Return(p)
			p.On("BuildImport", "app1", mock.Anything).Return(&b1, importErr).Run(func(args mock.Arguments) {
				r, ok := args.Get(1).(io.Reader)
				require.True(t, ok)
				data, err := io.ReadAll(r)
				require.NoError(t, err)
				require.Equal(t, "data", string(data))
				startResponse(t, r, " ")
			})

			var b2 structs.Build
			err := c.Post("/apps/app1/builds/import", stdsdk.RequestOptions{Body: strings.NewReader("data")}, &b2)

			if importErr == nil {
				require.NoError(t, err)
				require.Equal(t, b1, b2)
				return
			}

			require.ErrorIs(t, err, io.ErrUnexpectedEOF)
			require.Contains(t, log.String(), `at=BuildImport`)
			require.Contains(t, log.String(), `error="push failed"`)
		})
	}
}
