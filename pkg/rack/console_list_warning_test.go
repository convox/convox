package rack

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestConsoleListWarning(t *testing.T) {
	refused := consoleListWarning("console.example.org", errors.New("sandbox keys work only with the sandbox API"))
	if want := "WARNING: console.example.org did not list its racks: sandbox keys work only with the sandbox API\n"; refused != want {
		t.Errorf("got %q, want %q", refused, want)
	}

	unreachable := &url.Error{Op: "Get", URL: "https://console.example.org/racks", Err: errors.New("dial tcp: no such host")}
	if got := consoleListWarning("console.example.org", unreachable); got != "" {
		t.Errorf("an unreachable Console must stay quiet, got %q", got)
	}

	page := consoleListWarning("console.example.org", errors.New("<html>\n"+strings.Repeat("x", 500)))
	if strings.Count(page, "\n") != 1 || len(page) > 300 {
		t.Errorf("a long answer must be cut to one short line, got %d bytes", len(page))
	}
}
