package k8s

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestInstanceTerminateAnswersWhenApiStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTerminateLab(t, terminatePod("app", "web"))
		l.p.stopping = make(chan struct{})
		start := time.Now()
		l.refuse = start.Add(2 * time.Minute)
		time.AfterFunc(10*time.Second, l.p.BeginStop)

		require.NoError(t, l.p.InstanceTerminate(terminateNode))
		require.Equal(t, 15*time.Second, time.Since(start))
		require.Equal(t, ownHost(t), l.node().Annotations[AnnotationInstanceTerminate])

		time.Sleep(3 * time.Minute)
	})
}

func TestInstanceTerminateReturnsDrainErrorWhileApiStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTerminateLab(t, terminatePod("app", "web"))
		l.p.stopping = make(chan struct{})
		l.engineErr = errors.New("not authorized")
		start := time.Now()
		l.refuse = start.Add(12 * time.Second)
		time.AfterFunc(11*time.Second, l.p.BeginStop)

		require.ErrorContains(t, l.p.InstanceTerminate(terminateNode), "not authorized")
		require.Equal(t, 15*time.Second, time.Since(start))
	})
}
