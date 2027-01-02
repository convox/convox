package api_test

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdsdk"
	"github.com/stretchr/testify/require"
)

func putConfigForm(t *testing.T, c *stdsdk.Client, query, form string, length int) int {
	conn, err := net.Dial("tcp", c.Endpoint.Host)
	require.NoError(t, err)
	defer conn.Close()

	_, err = fmt.Fprintf(conn, "PUT /apps/app1/configs/config1%s HTTP/1.1\r\nHost: api\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: %d\r\n\r\n%s", query, length, form)
	require.NoError(t, err)

	tc, ok := conn.(*net.TCPConn)
	require.True(t, ok)
	require.NoError(t, tc.CloseWrite())

	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	defer res.Body.Close()

	return res.StatusCode
}

func TestAppConfigSet(t *testing.T) {
	for _, value := range []string{"", base64.StdEncoding.EncodeToString(make([]byte, 1<<20))} {
		testServer(t, func(c *stdsdk.Client, p *structs.MockProvider) {
			p.On("AppConfigSet", "app1", "config1", value).Return(nil)
			err := c.Put("/apps/app1/configs/config1", stdsdk.RequestOptions{Params: stdsdk.Params{"value": value}}, nil)
			require.NoError(t, err)
		})
	}

	testServer(t, func(c *stdsdk.Client, p *structs.MockProvider) {
		p.On("AppConfigSet", "app1", "config1", "").Return(nil)
		require.Equal(t, http.StatusOK, putConfigForm(t, c, "?value=", "", 0))
	})
}

func TestAppConfigSetWithoutValue(t *testing.T) {
	form := "value=" + strings.Repeat("a", 64<<10)
	tooLarge := "value=" + strings.Repeat("a", 10<<20)

	for name, tt := range map[string]struct {
		form   string
		length int
	}{
		"cut after the head": {"", len(form)},
		"cut in the middle":  {form[:20<<10], len(form)},
		"one byte short":     {form[:len(form)-1], len(form)},
		"no value":           {"other=1", 7},
		"over the limit":     {tooLarge, len(tooLarge)},
	} {
		t.Run(name, func(t *testing.T) {
			testServer(t, func(c *stdsdk.Client, _ *structs.MockProvider) {
				require.Equal(t, http.StatusBadRequest, putConfigForm(t, c, "", tt.form, tt.length))
			})
		})
	}
}
