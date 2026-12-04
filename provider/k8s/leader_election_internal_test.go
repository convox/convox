package k8s

import (
	"context"
	"errors"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	am "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestCampaignReelectsAfterLostLease(t *testing.T) {
	cs := fake.NewSimpleClientset()
	baseline := runtime.NumGoroutine()

	var active, overlap, terms int32
	elections := 0

	elect := func(onStarted func(context.Context), onStopped func()) error {
		elections++
		if elections > 3 {
			return errors.New("stop")
		}

		ctx, cancel := context.WithCancel(context.Background())

		return RunUsingLeaderElection(ctx, "ns1", "lease1", cs, func(lctx context.Context) {
			time.AfterFunc(50*time.Millisecond, cancel)
			onStarted(lctx)
		}, onStopped)
	}

	campaign("test", elect, func(ctx context.Context) {
		if atomic.AddInt32(&active, 1) > 1 {
			atomic.StoreInt32(&overlap, 1)
		}
		atomic.AddInt32(&terms, 1)
		<-ctx.Done()
		atomic.AddInt32(&active, -1)
	})

	require.Equal(t, int32(3), atomic.LoadInt32(&terms))
	require.Zero(t, atomic.LoadInt32(&overlap))

	host, err := os.Hostname()
	require.NoError(t, err)

	lease, err := cs.CoordinationV1().Leases("ns1").Get(context.Background(), "lease1", am.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, host, *lease.Spec.HolderIdentity)

	for deadline := time.Now().Add(5 * time.Second); runtime.NumGoroutine() > baseline && time.Now().Before(deadline); {
		time.Sleep(50 * time.Millisecond)
	}
	require.LessOrEqual(t, runtime.NumGoroutine(), baseline)
}
