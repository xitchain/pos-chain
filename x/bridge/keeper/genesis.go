package keeper

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func (k Keeper) InitGenesis(ctx sdk.Context, state types.GenesisState) {
	if state.FeeParams != nil {
		if err := k.SetFeeParams(ctx, *state.FeeParams); err != nil {
			panic(err)
		}
	}
	for _, escrow := range state.OutboundFeeEscrows {
		if err := k.setOutboundFeeEscrow(ctx, escrow); err != nil {
			panic(err)
		}
	}
	// The bank genesis is imported first (genesis module order).
	if err := k.validateHeldFees(ctx); err != nil {
		panic(err)
	}
	if state.RouteConfig != nil {
		config := *state.RouteConfig
		if config.SourceChainID == "" {
			config.SourceChainID = types.DefaultSourceChainID(ctx.ChainID())
		}
		if err := k.SetRouteConfig(ctx, config); err != nil {
			panic(err)
		}
		if state.Paused {
			encoded, err := json.Marshal(RouteState{Paused: true})
			if err != nil {
				panic(err)
			}
			ctx.KVStore(k.storeKey).Set(routeStateKey, encoded)
		}
		if state.OutstandingAmount != "" {
			amount, err := types.ParseNonNegativeAmount(state.OutstandingAmount)
			if err != nil {
				panic("invalid bridge outstanding amount")
			}
			k.setOutstandingAmount(ctx, amount)
		}
		if state.OutboundNonce != 0 {
			encoded := make([]byte, 8)
			binary.BigEndian.PutUint64(encoded, state.OutboundNonce)
			ctx.KVStore(k.storeKey).Set(types.KeyOutboundNonce, encoded)
		}
		if state.ControlNonce != 0 {
			k.setControlNonce(ctx, state.ControlNonce)
		}
		for _, value := range state.ProcessedSourceDeposits {
			id, _, err := types.ParseAttestationID(value)
			if err != nil {
				panic(err)
			}
			k.MarkProcessed(ctx, id)
		}
		version := state.SignerSetVersion
		if version == 0 {
			version = 1
		}
		k.setSignerSetVersion(ctx, version)
		if state.DailyUsage != nil {
			used, err := types.ParseAmount(state.DailyUsage.Amount)
			if err != nil {
				panic("invalid bridge daily usage amount")
			}
			k.setDailyUsage(ctx, config.RouteID, state.DailyUsage.UTCDay, used.BigInt())
		}
		switch {
		case state.OutboundDailyUsage != nil:
			used, err := types.ParseNonNegativeAmount(state.OutboundDailyUsage.Amount)
			if err != nil {
				panic("invalid bridge outbound daily usage amount")
			}
			if used.IsPositive() {
				k.setOutboundDailyUsage(ctx, config.RouteID, state.OutboundDailyUsage.UTCDay, used.BigInt())
			}
		case state.DailyUsage != nil:
			// A genesis exported before xitcoin-bridge-hardening-v3: its
			// daily_usage counted mints and burns together. As the store
			// migration does (MigrateSplitDailyUsage), the value also becomes
			// the outbound usage of that day, so neither direction can exceed
			// its limit when the genesis is imported on the same day. A
			// genesis exported from this version always carries
			// outbound_daily_usage when it carries daily_usage.
			used, err := types.ParseAmount(state.DailyUsage.Amount)
			if err != nil {
				panic("invalid bridge daily usage amount")
			}
			k.setOutboundDailyUsage(ctx, config.RouteID, state.DailyUsage.UTCDay, used.BigInt())
		}
		if err := k.SetCronosEndpoints(ctx, state.CronosEndpoints()); err != nil {
			panic(err)
		}
		for _, value := range state.ProcessedGuardianPauses {
			id, _, err := types.ParseAttestationID(value)
			if err != nil {
				panic(err)
			}
			k.markGuardianPauseProcessed(ctx, id)
		}
		for _, record := range state.AttestationRecords {
			id, err := record.ID()
			if err != nil {
				panic(err)
			}
			if err := k.setAttestationRecord(ctx, id, record); err != nil {
				panic(err)
			}
		}
		for _, record := range state.OutboundTransfers {
			id, err := record.ID()
			if err != nil {
				panic(err)
			}
			if err := k.setOutboundTransfer(ctx, id, record); err != nil {
				panic(err)
			}
		}
	}
}

func (k Keeper) ExportGenesis(ctx sdk.Context) types.GenesisState {
	config, found, err := k.GetRouteConfig(ctx)
	if err != nil {
		panic(err)
	}
	var fees *types.FeeParams
	if k.HasFeeParams(ctx) {
		params, err := k.GetFeeParams(ctx)
		if err != nil {
			panic(err)
		}
		fees = &params
	}
	escrows, err := k.OutboundFeeEscrows(ctx)
	if err != nil {
		panic(err)
	}
	if !found {
		genesis := types.DefaultGenesisState()
		genesis.FeeParams = fees
		genesis.OutboundFeeEscrows = escrows
		return genesis
	}
	state, err := k.GetRouteState(ctx)
	if err != nil {
		panic(err)
	}
	genesis := types.GenesisState{
		FeeParams:          fees,
		OutboundFeeEscrows: escrows,
		RouteConfig:        &config,
		Paused:             state.Paused,
		OutstandingAmount:  k.OutstandingAmount(ctx).String(),
	}
	value := ctx.KVStore(k.storeKey).Get(types.KeyOutboundNonce)
	if len(value) == 8 {
		genesis.OutboundNonce = binary.BigEndian.Uint64(value)
	}
	genesis.ControlNonce = k.ControlNonce(ctx)
	for _, id := range k.ProcessedSourceDeposits(ctx) {
		genesis.ProcessedSourceDeposits = append(genesis.ProcessedSourceDeposits, "0x"+hex.EncodeToString(id[:]))
	}
	for _, id := range k.ProcessedGuardianPauses(ctx) {
		genesis.ProcessedGuardianPauses = append(genesis.ProcessedGuardianPauses, types.HexID(id))
	}
	endpoints, err := k.GetCronosEndpoints(ctx)
	if err != nil {
		panic(err)
	}
	genesis.CronosVault, genesis.CronosAsset = endpoints.Vault, endpoints.Asset
	genesis.SignerSetVersion = k.SignerSetVersion(ctx)
	// The export context carries no block time, so the most recent bucket of
	// each direction is exported: imported on the same UTC day it keeps
	// counting against the daily limit; on a later day its key is never read.
	if day, used, found := k.LatestDailyUsage(ctx, config.RouteID); found {
		genesis.DailyUsage = &types.DailyUsage{UTCDay: day, Amount: used.String()}
	}
	if day, used, found := k.LatestOutboundDailyUsage(ctx, config.RouteID); found {
		genesis.OutboundDailyUsage = &types.DailyUsage{UTCDay: day, Amount: used.String()}
	}
	// With daily_usage, outbound_daily_usage is always present (amount "0"
	// when nothing was burned on that day), so the import does not take the
	// genesis for one exported before the split (see InitGenesis).
	if genesis.DailyUsage != nil && (genesis.OutboundDailyUsage == nil || genesis.OutboundDailyUsage.UTCDay < genesis.DailyUsage.UTCDay) {
		genesis.OutboundDailyUsage = &types.DailyUsage{UTCDay: genesis.DailyUsage.UTCDay, Amount: "0"}
	}
	if genesis.AttestationRecords, err = k.AttestationRecords(ctx); err != nil {
		panic(err)
	}
	if genesis.OutboundTransfers, err = k.OutboundTransfers(ctx); err != nil {
		panic(err)
	}
	return genesis
}
