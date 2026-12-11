package evmd

import (
	"bytes"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	bridgetypes "github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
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
	// The released handler refuses to run while the fee collector is the
	// empty placeholder, before changing anything.
	if BridgeFeeCollector == "" {
		_, err := app.bridgeHardeningV3Handler(ctx, upgradetypes.Plan{Name: BridgeHardeningV3UpgradeName, Height: ctx.BlockHeight()}, fromVM)
		require.ErrorIs(t, err, errBridgeFeeCollectorUnset)
		require.Zero(t, app.BridgeKeeper.OutboundDailyUsage(ctx, route.RouteID).Sign())
		require.False(t, app.BridgeKeeper.HasFeeParams(ctx))
	}
	versions, err := app.runBridgeHardeningV3(ctx, fromVM, testFeeCollector().String())
	require.NoError(t, err)
	require.Equal(t, uint64(2), versions[bridgetypes.ModuleName])
	require.Equal(t, big.NewInt(7), app.BridgeKeeper.DailyUsage(ctx, route.RouteID))
	require.Equal(t, big.NewInt(7), app.BridgeKeeper.OutboundDailyUsage(ctx, route.RouteID))
	fees, err := app.BridgeKeeper.GetFeeParams(ctx)
	require.NoError(t, err)
	require.Equal(t, bridgetypes.FeeParams{FeeBps: 10, MinOutboundFee: "1000000000000000000", FeeCollector: testFeeCollector().String()}, fees)
}

func testFeeCollector() sdk.AccAddress { return sdk.AccAddress(bytes.Repeat([]byte{0xfe}, 20)) }

func TestBridgeHardeningV3SetsTheDefaultCommission(t *testing.T) {
	app, ctx, _ := upgradeTestApp(t)

	// Unset, malformed and module collectors are refused.
	_, err := SetBridgeFeeDefaults(ctx, app.BridgeKeeper, "")
	require.ErrorIs(t, err, errBridgeFeeCollectorUnset)
	_, err = SetBridgeFeeDefaults(ctx, app.BridgeKeeper, "0x1234")
	require.ErrorIs(t, err, bridgetypes.ErrInvalidFeeParams)
	_, err = SetBridgeFeeDefaults(ctx, app.BridgeKeeper, authtypes.NewModuleAddress(bridgetypes.ModuleName).String())
	require.ErrorIs(t, err, bridgetypes.ErrInvalidFeeParams)
	_, err = SetBridgeFeeDefaults(ctx, app.BridgeKeeper, authtypes.NewModuleAddress(authtypes.FeeCollectorName).String())
	require.ErrorIs(t, err, bridgetypes.ErrInvalidFeeParams)
	require.False(t, app.BridgeKeeper.HasFeeParams(ctx))

	// A 0x collector is stored in bech32.
	written, err := SetBridgeFeeDefaults(ctx, app.BridgeKeeper, common.BytesToAddress(testFeeCollector()).Hex())
	require.NoError(t, err)
	require.True(t, written)
	fees, err := app.BridgeKeeper.GetFeeParams(ctx)
	require.NoError(t, err)
	require.Equal(t, testFeeCollector().String(), fees.FeeCollector)
	require.Equal(t, bridgetypes.DefaultFeeBps, fees.FeeBps)

	// Parameters already stored are kept.
	other := sdk.AccAddress(bytes.Repeat([]byte{0xfd}, 20)).String()
	written, err = SetBridgeFeeDefaults(ctx, app.BridgeKeeper, other)
	require.NoError(t, err)
	require.False(t, written)
	fees, err = app.BridgeKeeper.GetFeeParams(ctx)
	require.NoError(t, err)
	require.Equal(t, testFeeCollector().String(), fees.FeeCollector)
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

// On xitcoin-testnet-v2-1 the handler pays the commissions to the testnet
// bridge's Xitcoin submitter; on any other chain it still refuses to run
// while BridgeFeeCollector is empty.
func TestBridgeHardeningV3FeeCollectorPerChain(t *testing.T) {
	require.Equal(t, "xtc19ykatstnnlwmwkxcf3f63q0jykhuaq7lhzrsct",
		sdk.MustBech32ifyAddressBytes("xtc", common.HexToAddress(testnetBridgeFeeCollector).Bytes()))
	require.Equal(t, testnetBridgeFeeCollector, bridgeFeeCollectorFor(testnetBridgeChainID))
	require.Equal(t, BridgeFeeCollector, bridgeFeeCollectorFor("xitcoin"))

	app, ctx, _ := upgradeTestApp(t)
	fromVM := app.ModuleManager.GetVersionMap()
	fromVM[bridgetypes.ModuleName] = 1
	plan := upgradetypes.Plan{Name: BridgeHardeningV3UpgradeName, Height: ctx.BlockHeight()}
	if BridgeFeeCollector == "" {
		_, err := app.bridgeHardeningV3Handler(ctx.WithChainID("xitcoin"), plan, fromVM)
		require.ErrorIs(t, err, errBridgeFeeCollectorUnset)
		require.False(t, app.BridgeKeeper.HasFeeParams(ctx))
	}
	testnet := ctx.WithChainID(testnetBridgeChainID)
	versions, err := app.bridgeHardeningV3Handler(testnet, plan, fromVM)
	require.NoError(t, err)
	require.Equal(t, uint64(2), versions[bridgetypes.ModuleName])
	fees, err := app.BridgeKeeper.GetFeeParams(testnet)
	require.NoError(t, err)
	require.Equal(t, bridgetypes.FeeParams{
		FeeBps: bridgetypes.DefaultFeeBps, MinOutboundFee: "1000000000000000000",
		FeeCollector: sdk.AccAddress(common.HexToAddress(testnetBridgeFeeCollector).Bytes()).String(),
	}, fees)
}

// On xitcoin-testnet-v2-1 the upgrade sets the owner's limits (1.5 billion
// XTC per day and per transfer, outstanding cap 5.25 billion XTC) and keeps
// everything else of the route; other chains and other routes are untouched.
func TestBridgeHardeningV3SetsTheTestnetRouteLimits(t *testing.T) {
	app, ctx, _ := upgradeTestApp(t)
	route := testnetRouteBeforeV3()
	require.NoError(t, app.BridgeKeeper.SetRouteConfig(ctx, route))
	written, err := SetTestnetRouteLimits(ctx, app.BridgeKeeper)
	require.NoError(t, err)
	require.False(t, written)

	fromVM := app.ModuleManager.GetVersionMap()
	fromVM[bridgetypes.ModuleName] = 1
	plan := upgradetypes.Plan{Name: BridgeHardeningV3UpgradeName, Height: ctx.BlockHeight()}
	testnet := ctx.WithChainID(testnetBridgeChainID)
	_, err = app.bridgeHardeningV3Handler(testnet, plan, fromVM)
	require.NoError(t, err)
	got, found, err := app.BridgeKeeper.GetRouteConfig(testnet)
	require.NoError(t, err)
	require.True(t, found)
	want := route
	want.MaxTransferAmount = "1500000000000000000000000000"
	want.DailyLimit = "1500000000000000000000000000"
	want.MaxOutstandingAmount = "5250000000000000000000000000"
	require.Equal(t, want, got)
	limits, err := got.Limits()
	require.NoError(t, err)
	xtc := sdkmath.NewInt(1_000_000_000_000_000_000)
	require.True(t, limits.DailyLimit.Equal(xtc.MulRaw(1_500_000_000)))
	require.True(t, limits.MaxOutstandingAmount.Equal(xtc.MulRaw(5_250_000_000)))

	// A larger outstanding cap is kept.
	app2, ctx2, _ := upgradeTestApp(t)
	bigger := route
	bigger.MaxOutstandingAmount = "6000000000000000000000000000"
	require.NoError(t, app2.BridgeKeeper.SetRouteConfig(ctx2, bigger))
	written, err = SetTestnetRouteLimits(ctx2.WithChainID(testnetBridgeChainID), app2.BridgeKeeper)
	require.NoError(t, err)
	require.True(t, written)
	got, _, err = app2.BridgeKeeper.GetRouteConfig(ctx2)
	require.NoError(t, err)
	require.Equal(t, "6000000000000000000000000000", got.MaxOutstandingAmount)

	// Another route on the testnet chain ID is untouched.
	app3, ctx3, _ := upgradeTestApp(t)
	other := route
	other.RouteID = "cronos-testnet-xitcoin-testnet"
	require.NoError(t, app3.BridgeKeeper.SetRouteConfig(ctx3, other))
	written, err = SetTestnetRouteLimits(ctx3.WithChainID(testnetBridgeChainID), app3.BridgeKeeper)
	require.NoError(t, err)
	require.False(t, written)
	got, _, err = app3.BridgeKeeper.GetRouteConfig(ctx3)
	require.NoError(t, err)
	require.Equal(t, other, got)
}

func testnetRouteBeforeV3() bridgetypes.RouteConfig {
	return bridgetypes.RouteConfig{
		RouteID: testnetBridgeRouteID,
		BridgeSigners: []string{
			"0x00000000000000000000000000000000000000A1", "0x00000000000000000000000000000000000000A2", "0x00000000000000000000000000000000000000A3",
		},
		Guardian: "0x00000000000000000000000000000000000000B4", MaxTransferAmount: "100000000000000000000", DailyLimit: "500000000000000000000",
		MaxOutstandingAmount: "1000000000000000000000000", Enabled: true, SourceChainID: bridgetypes.CronosTestnetChainID,
	}
}
