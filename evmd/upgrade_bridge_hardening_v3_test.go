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

func TestBridgeHardeningV3SetsTheTestnetCronosEndpoints(t *testing.T) {
	app, ctx, _ := upgradeTestApp(t)
	route := bridgetypes.RouteConfig{
		RouteID: testnetBridgeRouteID,
		BridgeSigners: []string{
			"0x00000000000000000000000000000000000000A1", "0x00000000000000000000000000000000000000A2", "0x00000000000000000000000000000000000000A3",
		},
		Guardian: "0x00000000000000000000000000000000000000B4", MaxTransferAmount: "10", DailyLimit: "100", MaxOutstandingAmount: "1000",
		SourceChainID: bridgetypes.CronosTestnetChainID,
	}
	require.NoError(t, app.BridgeKeeper.SetRouteConfig(ctx, route))

	// Another chain ID: nothing is written.
	written, err := SetTestnetCronosEndpoints(ctx, app.BridgeKeeper)
	require.NoError(t, err)
	require.False(t, written)

	testnet := ctx.WithChainID(testnetBridgeChainID)
	written, err = SetTestnetCronosEndpoints(testnet, app.BridgeKeeper)
	require.NoError(t, err)
	require.True(t, written)
	endpoints, err := app.BridgeKeeper.GetCronosEndpoints(testnet)
	require.NoError(t, err)
	require.Equal(t, bridgetypes.CronosEndpoints{Vault: testnetCronosBridgeVault, Asset: testnetCronosXTCToken}, endpoints)

	// Idempotent.
	written, err = SetTestnetCronosEndpoints(testnet, app.BridgeKeeper)
	require.NoError(t, err)
	require.False(t, written)

	// A route that is not the deployed one gets nothing.
	app2, ctx2, _ := upgradeTestApp(t)
	other := route
	other.RouteID = "cronos-testnet-xitcoin-testnet"
	require.NoError(t, app2.BridgeKeeper.SetRouteConfig(ctx2, other))
	written, err = SetTestnetCronosEndpoints(ctx2.WithChainID(testnetBridgeChainID), app2.BridgeKeeper)
	require.NoError(t, err)
	require.False(t, written)
}
