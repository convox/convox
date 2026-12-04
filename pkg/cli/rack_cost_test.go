package cli_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/convox/convox/pkg/cli"
	mocksdk "github.com/convox/convox/pkg/mock/sdk"
	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/stretchr/testify/require"
)

func fxSystemCost() *structs.SystemCost {
	return &structs.SystemCost{
		MonthStart:      time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
		AsOf:            time.Date(2026, 4, 24, 12, 0, 0, 0, time.UTC),
		SpendUsd:        30.5,
		TrackingEnabled: true,
		Pools: []structs.NodePoolCostLine{
			{Pool: "np101", Label: "bulk", InstanceType: "Standard_D16s_v5", CapacityType: "spot", Nodes: 0, NodeHours: 40, SpendUsd: 25.5, AppsUsd: 6.25, OtherUsd: 1.25, IdleUsd: 18},
			{Pool: "default", InstanceType: "mixed", CapacityType: "on-demand", Nodes: 3, NodeHours: 120.25, SpendUsd: 5, AppsUsd: 3, OtherUsd: 1, IdleUsd: 1},
		},
	}
}

func TestRackCost(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemCost", structs.SystemCostOptions{}).Return(fxSystemCost(), nil)

		res, err := testExecute(e, "rack cost", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code, "stderr: %s", res.Stderr)
		res.RequireStdout(t, []string{
			"POOL     LABEL  INSTANCE          CAPACITY   NODES  NODE-HOURS  SPEND-USD  APPS-USD  OTHER-USD  IDLE-USD",
			"np101    bulk   Standard_D16s_v5  spot       0      40.00       $25.50     $6.25     $1.25      $18.00",
			"default         mixed             on-demand  3      120.25      $5.00      $3.00     $1.00      $1.00",
			"TOTAL: $30.50",
		})
	})
}

func TestRackCostRange(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		fx := fxSystemCost()
		fx.RangeStart, fx.RangeEnd, fx.HistoryStart = "2026-04-01", "2026-04-02", "2026-04-02"
		fx.Pools = fx.Pools[:1]
		fx.SpendUsd = 25.5
		opts := structs.SystemCostOptions{Start: options.String("2026-04-01"), End: options.String("2026-04-02")}
		i.On("SystemCost", opts).Return(fx, nil)

		res, err := testExecute(e, "rack cost --start 2026-04-01 --end 2026-04-02", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code, "stderr: %s", res.Stderr)
		res.RequireStdout(t, []string{
			"Range: 2026-04-01 to 2026-04-02 (UTC)",
			"Node pool history starts 2026-04-02",
			"POOL   LABEL  INSTANCE          CAPACITY  NODES  NODE-HOURS  SPEND-USD  APPS-USD  OTHER-USD  IDLE-USD",
			"np101  bulk   Standard_D16s_v5  spot      0      40.00       $25.50     $6.25     $1.25      $18.00",
			"TOTAL: $25.50",
		})
	})
}

func TestRackCostRangeNoHistory(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		fx := &structs.SystemCost{TrackingEnabled: true, Pools: []structs.NodePoolCostLine{}, RangeStart: "2026-04-02", RangeEnd: "2026-04-02"}
		i.On("SystemCost", structs.SystemCostOptions{Start: options.String("2026-04-02")}).Return(fx, nil)

		res, err := testExecute(e, "rack cost --start 2026-04-02", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code, "stderr: %s", res.Stderr)
		require.Contains(t, res.Stdout, "No node pool history stored yet\n")
	})
}

func TestRackCostNotices(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		fx := fxSystemCost()
		fx.TrackingEnabled = false
		fx.WarningCount = 2
		i.On("SystemCost", structs.SystemCostOptions{}).Return(fx, nil)

		res, err := testExecute(e, "rack cost", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code, "stderr: %s", res.Stderr)
		require.Contains(t, res.Stdout, "Cost tracking is disabled on this rack.")
		require.Contains(t, res.Stdout, "2 node(s) have no list price for their instance type; their cost shows as $0\n")
	})
}

func TestRackCostJSON(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		fx := fxSystemCost()
		fx.TrackingEnabled = false
		fx.WarningCount = 1
		i.On("SystemCost", structs.SystemCostOptions{}).Return(fx, nil)

		res, err := testExecute(e, "rack cost --format json", nil)
		require.NoError(t, err)
		require.Equal(t, 0, res.Code, "stderr: %s", res.Stderr)

		expected, err := json.MarshalIndent(fx, "", "  ")
		require.NoError(t, err)
		require.Equal(t, string(expected)+"\n", res.Stdout)
	})
}

func TestRackCostOldRack(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		i.On("SystemCost", structs.SystemCostOptions{}).Return(nil, fmt.Errorf("response status 404"))

		res, err := testExecute(e, "rack cost", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: node pool cost requires rack version 3.26.2 or later"})
	})
}

func TestRackCostBadInput(t *testing.T) {
	testClient(t, func(e *cli.Engine, i *mocksdk.Interface) {
		res, err := testExecute(e, "rack cost --start 04/01/2026", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{"ERROR: --start must be YYYY-MM-DD"})

		res, err = testExecute(e, "rack cost --format csv", nil)
		require.NoError(t, err)
		require.Equal(t, 1, res.Code)
		res.RequireStderr(t, []string{`ERROR: --format must be "table" or "json"`})

		i.AssertNotCalled(t, "SystemCost")
	})
}
