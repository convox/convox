package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdapi"
)

func renderStatusCode(w io.Writer, code int) error {
	_, err := fmt.Fprintf(w, "F1E49A85-0AD7-4AEF-A618-C249C6E6568D:%d\n", code)
	return err
}

// abortStarted drops the connection once the response has begun, because an
// error written after a 200 reads as success. The flush keeps a router from
// retrying a request whose response it never saw.
func abortStarted(c *stdapi.Context, err error) error {
	if c.Response().Code() == 0 {
		return err
	}

	_ = c.Logger().Error(err)
	c.Response().Flush()
	panic(http.ErrAbortHandler)
}

// requestTID reads the tenant ID stamped on the request. X-Convox-TID is the
// form every producer sets; the unprefixed spelling has none, so on a rack
// serving tenants it can only be caller input and is ignored there.
func requestTID(c *stdapi.Context) string {
	if tid := c.Header("X-Convox-TID"); tid != "" {
		return tid
	}
	if options.GetFeatureGates()[options.FeatureGateTid] {
		return ""
	}
	return c.Header("Convox-TID")
}

var machineRunDeniedHeaders = []string{
	"Ephemeral-Storage",
	"Network-Egress",
	"Run-Tolerations",
	"Runtime-Class",
	"System-Critical",
	"Volume-Claims",
	"Volumes",
}

// checkMachineRun refuses run options that are not available to a request with
// X-Convox-MID, which the Console adds for a machine.
func checkMachineRun(c *stdapi.Context) error {
	if c.Header("X-Convox-MID") == "" {
		return nil
	}

	for _, h := range machineRunDeniedHeaders {
		if c.Header(h) != "" {
			return structs.ErrBadRequest("%s is not available on this rack", h)
		}
	}

	for _, kv := range strings.Split(c.Header("Run-Labels"), ",") {
		if strings.HasPrefix(strings.TrimSpace(kv), structs.SandboxLabel) {
			return structs.ErrBadRequest("sandboxes on this rack are created through the Console")
		}
	}

	return nil
}

func contextFrom(c *stdapi.Context) context.Context {
	ctx := context.WithValue(c.Context(), structs.ConvoxTIDCtxKey, requestTID(c))
	if v, ok := c.Get(structs.ConvoxJwtUserParam).(string); ok && v != "" {
		ctx = context.WithValue(ctx, structs.ConvoxJwtUserCtxKey, v)
	}
	return ctx
}

// copyLogs stops the stream when the client hangs up. After the stream ends it
// keeps reading until then: closing with unread input resets the connection.
func copyLogs(c *stdapi.Context, r io.ReadCloser) error {
	return copyLogsTo(c, c, r)
}

func copyLogLines(c *stdapi.Context, r io.ReadCloser, keep func([]byte) []byte) error {
	w := &logLines{w: c, keep: keep}
	err := copyLogsTo(c, w, r)
	_ = w.flush()

	return err
}

func copyLogsTo(c *stdapi.Context, w io.Writer, r io.ReadCloser) error {
	ws := c.Websocket()
	gone := make(chan struct{})

	go func() {
		defer ws.Close()

		ws.SetPingHandler(func(string) error { return nil })

		for {
			if _, _, err := ws.NextReader(); err != nil {
				close(gone)
				r.Close()
				return
			}
		}
	}()

	_, err := io.Copy(w, r)

	select {
	case <-gone:
		return nil
	default:
	}

	_ = ws.NetConn().SetReadDeadline(time.Now().Add(5 * time.Minute))

	return err
}
