package cli

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/sdk"
	"github.com/convox/stdcli"
)

func init() {
	register("rack cost", "show node pool cost for the rack", RackCost, stdcli.CommandOptions{
		Flags: []stdcli.Flag{
			flagRack,
			stdcli.StringFlag("start", "", "first UTC day to include (YYYY-MM-DD)"),
			stdcli.StringFlag("end", "", "last UTC day to include (YYYY-MM-DD)"),
			stdcli.StringFlag("format", "", `output format: "table" (default) or "json"`),
		},
		Validate: stdcli.Args(0),
	})
}

func RackCost(rack sdk.Interface, c *stdcli.Context) error {
	if _, _, err := parseCostDateRange(c); err != nil {
		return err
	}

	format := c.String("format")
	if format == "" {
		format = "table"
	}
	if format != "table" && format != "json" {
		return fmt.Errorf(`--format must be "table" or "json"`)
	}

	var opts structs.SystemCostOptions
	if v := c.String("start"); v != "" {
		opts.Start = &v
	}
	if v := c.String("end"); v != "" {
		opts.End = &v
	}

	cost, err := rack.SystemCost(opts)
	if err != nil {
		return wrapVersionGateSince(err, "node pool cost", "3.26.2")
	}
	if cost == nil {
		return fmt.Errorf("no node pool cost returned")
	}

	if format == "json" {
		data, err := json.MarshalIndent(cost, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(c.Writer(), string(data))
		return nil
	}

	if !cost.TrackingEnabled {
		fmt.Fprintln(c.Writer(), trackingDisabledNotice)
	}
	if cost.RangeStart != "" {
		fmt.Fprintf(c.Writer(), "Range: %s to %s (UTC)\n", cost.RangeStart, cost.RangeEnd)
		switch {
		case cost.HistoryStart == "":
			fmt.Fprintln(c.Writer(), "No node pool history stored yet")
		case cost.HistoryStart > cost.RangeStart:
			fmt.Fprintf(c.Writer(), "Node pool history starts %s\n", cost.HistoryStart)
		}
	}

	t := c.Table("POOL", "LABEL", "INSTANCE", "CAPACITY", "NODES", "NODE-HOURS", "SPEND-USD", "APPS-USD", "OTHER-USD", "IDLE-USD")
	for _, p := range cost.Pools {
		t.AddRow(
			p.Pool,
			p.Label,
			p.InstanceType,
			p.CapacityType,
			strconv.Itoa(p.Nodes),
			fmt.Sprintf("%.2f", p.NodeHours),
			fmt.Sprintf("$%.2f", p.SpendUsd),
			fmt.Sprintf("$%.2f", p.AppsUsd),
			fmt.Sprintf("$%.2f", p.OtherUsd),
			fmt.Sprintf("$%.2f", p.IdleUsd),
		)
	}
	if err := t.Print(); err != nil {
		return err
	}
	fmt.Fprintf(c.Writer(), "TOTAL: $%.2f\n", cost.SpendUsd)

	if cost.WarningCount > 0 {
		fmt.Fprintf(c.Writer(), "%d node(s) have no list price for their instance type; their cost shows as $0\n", cost.WarningCount)
	}

	return nil
}
