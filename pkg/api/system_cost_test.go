package api_test

import (
	"net/http"
	"testing"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/stdsdk"
	"github.com/stretchr/testify/require"
)

func TestSystemCostNoOptions(t *testing.T) {
	testServer(t, func(c *stdsdk.Client, p *structs.MockProvider) {
		c1 := &structs.SystemCost{SpendUsd: 1.5, Pools: []structs.NodePoolCostLine{{Pool: "default", SpendUsd: 1.5}}}
		var c2 *structs.SystemCost
		p.On("SystemCost", structs.SystemCostOptions{}).Return(c1, nil)
		err := c.Get("/system/cost", stdsdk.RequestOptions{}, &c2)
		require.NoError(t, err)
		require.Equal(t, c1, c2)
	})
}

func TestSystemCostRange(t *testing.T) {
	testServer(t, func(c *stdsdk.Client, p *structs.MockProvider) {
		c1 := &structs.SystemCost{SpendUsd: 0.5, Pools: []structs.NodePoolCostLine{}, RangeStart: "2026-10-01", RangeEnd: "2026-10-02"}
		var c2 *structs.SystemCost
		opts := structs.SystemCostOptions{Start: options.String("2026-10-01"), End: options.String("2026-10-02")}
		ro := stdsdk.RequestOptions{Query: stdsdk.Query{"start": "2026-10-01", "end": "2026-10-02"}}
		p.On("SystemCost", opts).Return(c1, nil)
		err := c.Get("/system/cost", ro, &c2)
		require.NoError(t, err)
		require.Equal(t, c1, c2)
	})
}

func TestSystemCostBadRequest(t *testing.T) {
	testServer(t, func(c *stdsdk.Client, p *structs.MockProvider) {
		var c1 *structs.SystemCost
		opts := structs.SystemCostOptions{Start: options.String("10/01/2026")}
		ro := stdsdk.RequestOptions{Query: stdsdk.Query{"start": "10/01/2026"}}
		p.On("SystemCost", opts).Return(nil, structs.ErrBadRequest("start must be YYYY-MM-DD"))
		err := c.Get("/system/cost", ro, &c1)
		require.EqualError(t, err, "start must be YYYY-MM-DD")
		require.Nil(t, c1)
	})
}

func TestSystemCostRejectedOnGatedRack(t *testing.T) {
	t.Setenv("FEATURE_GATES", "tid=true")

	testServer(t, func(c *stdsdk.Client, p *structs.MockProvider) {
		req, err := http.NewRequest(http.MethodGet, c.Endpoint.String()+"/system/cost", nil)
		require.NoError(t, err)

		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer res.Body.Close()

		require.Equal(t, http.StatusForbidden, res.StatusCode)
		p.AssertNotCalled(t, "SystemCost")
	})
}
