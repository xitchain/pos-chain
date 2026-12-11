package evmd

import (
	"context"
	"errors"

	bridgekeeper "github.com/xitcoin-xtc/pos-chain/x/bridge/keeper"
	bridgetypes "github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
)

// BridgeHardeningV3UpgradeName is the coordinated binary upgrade that
// changes which x/bridge transactions are valid:
//
//   - inbound mints and outbound burns have separate daily buckets, each
//     limited by the route's daily_limit (x/bridge consensus version 1 to 2,
//     see bridgekeeper.Keeper.MigrateSplitDailyUsage);
//   - a guardian pause must expire within 24 hours of the block time, a pause
//     of a route that is already paused succeeds and consumes its ID, and a
//     pause reads only the route ID and guardian of the stored configuration;
//   - an outbound transfer to the Cronos bridge vault or to the Cronos XTC
//     token contract (bridgetypes.CronosEndpoints) is refused. On
//     xitcoin-testnet-v2-1 the handler stores the Cronos Testnet deployment
//     (see SetTestnetCronosEndpoints);
//   - every transfer pays a bridge commission, charged to the client in the
//     same transaction and sent to a fee collector: inbound
//     floor(amount * fee_bps / 10000) out of the mint, outbound
//     max(min_outbound_fee, amount * fee_bps / 10000) on top of the net
//     amount burned and released on Cronos. The handler stores fee_bps 10
//     (0.10 %), min_outbound_fee 1 XTC and the collector of the chain
//     (bridgeFeeCollectorFor, SetBridgeFeeDefaults). Only the bridge authority changes them
//     afterwards (MsgUpdateFeeParams).
//
// It adds no store (the commission parameters live under bridge store key
// 0x0f) and removes none.
const BridgeHardeningV3UpgradeName = "xitcoin-bridge-hardening-v3"

// BridgeFeeCollector is the Xitcoin account (bech32, or 0x hex) that receives
// the bridge commissions from the xitcoin-bridge-hardening-v3 upgrade on, on
// any chain other than xitcoin-testnet-v2-1 (mainnet sets fee_params in its
// genesis instead).
//
// PLACEHOLDER: it must be set before a release for such a chain is built.
// While it is empty, the upgrade handler refuses to run there and the chain
// halts at the upgrade height instead of starting without a collector.
const BridgeFeeCollector = ""

// testnetBridgeFeeCollector receives the commissions on xitcoin-testnet-v2-1:
// the testnet bridge's Xitcoin submitter account,
// xtc19ykatstnnlwmwkxcf3f63q0jykhuaq7lhzrsct (test funds only). Written in
// hex so that it does not depend on the bech32 prefix.
const testnetBridgeFeeCollector = "0x292dd5c1739fddb758d84c53a881f225afce83df"

// bridgeFeeCollectorFor returns the collector the upgrade stores on a chain.
func bridgeFeeCollectorFor(chainID string) string {
	if chainID == testnetBridgeChainID {
		return testnetBridgeFeeCollector
	}
	return BridgeFeeCollector
}

// errBridgeFeeCollectorUnset stops the upgrade while BridgeFeeCollector is
// the empty placeholder.
var errBridgeFeeCollectorUnset = errors.New("xitcoin-bridge-hardening-v3: no fee collector for this chain (BridgeFeeCollector is not set); build the release with the fee collector address")

// The Cronos Testnet (338) deployment of the xitcoin-testnet-v2-1 route
// (contracts repository, deployments/cronos-testnet.json).
const (
	testnetBridgeChainID     = "xitcoin-testnet-v2-1"
	testnetBridgeRouteID     = "0x21121c16b53a726056a6683f00c7eb4da5501ce8a2abc8a4677e06f1e94b5cd9"
	testnetCronosBridgeVault = "0x1c94273C0b199b139D82da3786C9eCbE189D5919"
	testnetCronosXTCToken    = "0x21c2B745302353DB64C7bbf5c67B13BdA5b1Da5c"
)

func (app EVMD) bridgeHardeningV3Handler(ctx context.Context, _ upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
	return app.runBridgeHardeningV3(ctx, fromVM, bridgeFeeCollectorFor(sdk.UnwrapSDKContext(ctx).ChainID()))
}

func (app EVMD) runBridgeHardeningV3(ctx context.Context, fromVM module.VersionMap, feeCollector string) (module.VersionMap, error) {
	if feeCollector == "" {
		return nil, errBridgeFeeCollectorUnset
	}
	versions, err := app.ModuleManager.RunMigrations(ctx, app.Configurator(), fromVM)
	if err != nil {
		return nil, err
	}
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	if _, err := SetTestnetCronosEndpoints(sdkCtx, app.BridgeKeeper); err != nil {
		return nil, err
	}
	if _, err := SetBridgeFeeDefaults(sdkCtx, app.BridgeKeeper, feeCollector); err != nil {
		return nil, err
	}
	return versions, nil
}

// SetBridgeFeeDefaults stores the default commission (fee_bps
// bridgetypes.DefaultFeeBps, min_outbound_fee
// bridgetypes.DefaultMinOutboundFee) paid to feeCollector, unless commission
// parameters are already stored (set in genesis or by the authority), and
// reports whether it wrote them. The collector must be a valid account that
// is neither a module nor a blocked account.
func SetBridgeFeeDefaults(ctx sdk.Context, bridge bridgekeeper.Keeper, feeCollector string) (bool, error) {
	collector, err := bridgetypes.NormalizeFeeCollector(feeCollector)
	if err != nil {
		return false, err
	}
	if collector == "" {
		return false, errBridgeFeeCollectorUnset
	}
	if bridge.HasFeeParams(ctx) {
		return false, nil
	}
	params := bridgetypes.FeeParams{
		FeeBps: bridgetypes.DefaultFeeBps, MinOutboundFee: bridgetypes.DefaultMinOutboundFee().String(), FeeCollector: collector,
	}
	if err := bridge.SetFeeParams(ctx, params); err != nil {
		return false, err
	}
	ctx.Logger().With("upgrade", BridgeHardeningV3UpgradeName).Info("stored bridge commission",
		"fee_bps", params.FeeBps, "min_outbound_fee", params.MinOutboundFee, "fee_collector", params.FeeCollector)
	return true, nil
}

// SetTestnetCronosEndpoints stores the Cronos Testnet vault and tXTC token as
// the refused outbound destinations of the xitcoin-testnet-v2-1 route. It
// writes nothing on another chain, without a valid route, when the route is
// not the deployed route fed by Cronos Testnet, or when endpoints are already
// stored, and reports whether it wrote them. Mainnet sets them in genesis
// (cronos_vault, cronos_asset).
func SetTestnetCronosEndpoints(ctx sdk.Context, bridge bridgekeeper.Keeper) (bool, error) {
	if ctx.ChainID() != testnetBridgeChainID {
		return false, nil
	}
	config, found, err := bridge.GetRouteConfig(ctx)
	if err != nil || !found {
		ctx.Logger().With("upgrade", BridgeHardeningV3UpgradeName).Error("bridge Cronos endpoints not set: no valid route", "error", err)
		return false, nil
	}
	if config.RouteID != testnetBridgeRouteID || config.EffectiveSourceChainID(ctx.ChainID()) != bridgetypes.CronosTestnetChainID {
		ctx.Logger().With("upgrade", BridgeHardeningV3UpgradeName).Error("bridge Cronos endpoints not set: unexpected route", "route_id", config.RouteID)
		return false, nil
	}
	current, err := bridge.GetCronosEndpoints(ctx)
	if err != nil {
		return false, err
	}
	if !current.IsEmpty() {
		return false, nil
	}
	if err := bridge.SetCronosEndpoints(ctx, bridgetypes.CronosEndpoints{Vault: testnetCronosBridgeVault, Asset: testnetCronosXTCToken}); err != nil {
		return false, err
	}
	ctx.Logger().With("upgrade", BridgeHardeningV3UpgradeName).Info("stored bridge Cronos endpoints", "vault", testnetCronosBridgeVault, "asset", testnetCronosXTCToken)
	return true, nil
}
