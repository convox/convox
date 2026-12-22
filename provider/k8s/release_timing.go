package k8s

import (
	"fmt"
	"strings"
	"time"
)

var slowPromote = 10 * time.Second

type promoteTimer struct {
	app     string
	id      string
	started time.Time
	name    string
	since   time.Time
	steps   []string
}

func newPromoteTimer(app, id string) *promoteTimer {
	now := time.Now()

	return &promoteTimer{app: app, id: id, started: now, name: "validate", since: now}
}

func (t *promoteTimer) step(name string) {
	now := time.Now()

	t.steps = append(t.steps, fmt.Sprintf("%s=%d", t.name, now.Sub(t.since).Milliseconds()))
	t.name, t.since = name, now
}

func (t *promoteTimer) finish() {
	elapsed := time.Since(t.started)
	if elapsed < slowPromote {
		return
	}

	t.step("")
	fmt.Printf("ns=release at=slow_promote app=%s id=%s elapsed=%d %s\n", t.app, t.id, elapsed.Milliseconds(), strings.Join(t.steps, " "))
}
