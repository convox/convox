package k8s_test

import (
	"testing"
	"time"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/provider/k8s"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/kubernetes/fake"
)

func TestAccumulateBudgetAppSkipsStaleTick(t *testing.T) {
	t.Setenv("COST_TRACKING_ENABLE", "true")
	testProvider(t, func(p *k8s.Provider) {
		kk, _ := p.Cluster.(*fake.Clientset)
		now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
		require.NoError(t, appCreate(kk, "rack1", "app1"))
		writeState(t, kk, "rack1-app1", &structs.AppBudgetState{
			MonthStart:            startOfApril(),
			CurrentMonthSpendUsd:  5,
			CurrentMonthSpendAsOf: now.Add(10 * time.Minute),
		})
		servicePodFixture(t, kk, "rack1-app1", "p1", "node1", "m5.large", map[string]string{"service": "web"})

		require.NoError(t, k8s.AccumulateBudgetAppForTest(p, "app1", now))

		_, state, err := p.AppBudgetGet("app1")
		require.NoError(t, err)
		require.Equal(t, 5.0, state.CurrentMonthSpendUsd)
		require.True(t, state.CurrentMonthSpendAsOf.Equal(now.Add(10*time.Minute)))

		require.NoError(t, k8s.AccumulateBudgetAppForTest(p, "app1", now.Add(70*time.Minute)))

		_, state, err = p.AppBudgetGet("app1")
		require.NoError(t, err)
		require.InDelta(t, 5.096, state.CurrentMonthSpendUsd, 1e-9)
	})
}
