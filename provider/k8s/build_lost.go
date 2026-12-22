package k8s

import (
	"fmt"
	"strings"
	"time"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	ac "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const lostBuildAttempts = 5

var lostBuildRetryDelay = 2 * time.Second

// failLostBuild fails the build of a deleted build pod that never reported a result.
func (p *Provider) failLostBuild(pd *ac.Pod) error {
	env := map[string]string{}
	for i := range pd.Spec.Containers {
		for _, e := range pd.Spec.Containers[i].Env {
			env[e.Name] = e.Value
		}
	}

	app, id := env["BUILD_APP"], env["BUILD_ID"]
	if app == "" || id == "" {
		return nil
	}

	ns := p.AppNamespace(app)
	if tid := env["CONVOX_TID"]; tid != "" {
		ns = p.tidNamespace(tid, app)
	}

	reason := lostBuildReason(pd, app)

	failed, err := p.failRunningBuild(ns, id, pd.Name, reason)
	for attempt := 1; err != nil; attempt++ {
		if attempt == lostBuildAttempts {
			return err
		}
		time.Sleep(lostBuildRetryDelay)
		failed, err = p.failRunningBuild(ns, id, pd.Name, reason)
	}
	if !failed {
		return nil
	}

	fmt.Printf("build failed: %s/%s: %s\n", ns, id, reason)

	return p.EventSend("build:create", structs.EventSendOptions{
		Data:  map[string]string{"actor": env["CONVOX_ACTOR"], "app": app, "id": id},
		Error: options.String(reason),
	})
}

func (p *Provider) failRunningBuild(ns, id, process, reason string) (bool, error) {
	kb, err := p.Convox.ConvoxV1().Builds(ns).Get(strings.ToLower(id), am.GetOptions{})
	if k8serrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	if kb.Spec.Status != "running" || kb.Spec.Process != process {
		return false, nil
	}

	kb.Spec.Ended = time.Now().UTC().Format(common.SortableTime)
	kb.Spec.Reason = reason
	kb.Spec.Status = "failed"

	if _, err := p.Convox.ConvoxV1().Builds(ns).Update(kb); err != nil {
		return false, err
	}

	return true, nil
}

func lostBuildReason(pd *ac.Pod, container string) string {
	reason := "build pod was deleted before the build reported a result"

	for i := range pd.Status.Conditions {
		if c := &pd.Status.Conditions[i]; c.Type == ac.DisruptionTarget && c.Status == ac.ConditionTrue && c.Message != "" {
			return fmt.Sprintf("%s: %s", reason, strings.TrimSpace(c.Message))
		}
	}

	for i := range pd.Status.ContainerStatuses {
		cs := &pd.Status.ContainerStatuses[i]
		if t := cs.State.Terminated; t != nil && cs.Name == container {
			return fmt.Sprintf("%s: %s, exit code %d", reason, t.Reason, t.ExitCode)
		}
	}

	return reason
}
