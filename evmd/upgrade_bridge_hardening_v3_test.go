package evmd

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"

	bridgetypes "github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
)

// A testnet node upgrading from x/bridge consensus version 1 has one daily
// bucket shared by both directions; after the upgrade both directions count
// that day's combined usage.
func TestBridgeHardeningV3SplitsTheDailyUsage(t *testing.T) {
	app, ctx, _ := upgradeTestApp(t)
	require.True(t, app.UpgradeKeeper.HasHandler(BridgeHardeningV3UpgradeName))
	route := bridgetypes.RouteConfig{
		RouteID: "0x21121c16b53a726056a6683f00c7eb4da5501ce8a2abc8a4677e06f1e94b5cd9",
		BridgeSigners: []string{
			"0x00000000000000000000000000000000000000A1", "0x00000000000000000000000000000000000000A2", "0x00000000000000000000000000000000000000A3",
		},
		Guardian: "0x00000000000000000000000000000000000000B4", MaxTransferAmount: "10", DailyLimit: "100", MaxOutstandingAmount: "1000",
	}
	require.NoError(t, app.BridgeKeeper.SetRouteConfig(ctx, route))
	require.NoError(t, app.BridgeKeeper.CheckAndRecordLimits(ctx, withEnabled(route), "7"))
	require.Zero(t, app.BridgeKeeper.OutboundDailyUsage(ctx, route.RouteID).Sign())

	fromVM := app.ModuleManager.GetVersionMap()
	require.Equal(t, uint64(2), fromVM[bridgetypes.ModuleName])
	fromVM[bridgetypes.ModuleName] = 1
	versions, err := app.bridgeHardeningV3Handler(ctx, upgradetypes.Plan{Name: BridgeHardeningV3UpgradeName, Height: ctx.BlockHeight()}, fromVM)
	require.NoError(t, err)
	require.Equal(t, uint64(2), versions[bridgetypes.ModuleName])
	require.Equal(t, big.NewInt(7), app.BridgeKeeper.DailyUsage(ctx, route.RouteID))
	require.Equal(t, big.NewInt(7), app.BridgeKeeper.OutboundDailyUsage(ctx, route.RouteID))
}

func withEnabled(route bridgetypes.RouteConfig) bridgetypes.RouteConfig {
	route.Enabled = true
	return route
}
