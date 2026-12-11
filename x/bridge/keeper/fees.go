package keeper

import (
	"encoding/json"
	"fmt"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	errorsmod "cosmossdk.io/errors"
	sdkmath "cosmossdk.io/math"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

// GetFeeParams returns the stored commission parameters, or
// types.ZeroFeeParams on a chain that never set them.
func (k Keeper) GetFeeParams(ctx sdk.Context) (types.FeeParams, error) {
	value := ctx.KVStore(k.storeKey).Get(types.KeyFeeParams)
	if len(value) == 0 {
		return types.ZeroFeeParams(), nil
	}
	var params types.FeeParams
	if err := json.Unmarshal(value, &params); err != nil {
		return types.FeeParams{}, err
	}
	if err := params.Validate(); err != nil {
		return types.FeeParams{}, err
	}
	return params, nil
}

// HasFeeParams reports whether commission parameters were ever stored.
func (k Keeper) HasFeeParams(ctx sdk.Context) bool {
	return ctx.KVStore(k.storeKey).Has(types.KeyFeeParams)
}

// SetFeeParams stores validated commission parameters. The fee collector
// must not be the bridge module account or an address the bank refuses to
// pay (module accounts).
func (k Keeper) SetFeeParams(ctx sdk.Context, params types.FeeParams) error {
	if params.MinOutboundFee == "" {
		params.MinOutboundFee = "0"
	}
	if err := params.Validate(); err != nil {
		return err
	}
	if params.FeeCollector != "" {
		collector, err := sdk.AccAddressFromBech32(params.FeeCollector)
		if err != nil {
			return errorsmod.Wrap(types.ErrInvalidFeeParams, "invalid fee collector address")
		}
		if collector.Equals(authtypes.NewModuleAddress(types.ModuleName)) || (k.bankKeeper != nil && k.bankKeeper.BlockedAddr(collector)) {
			return errorsmod.Wrap(types.ErrInvalidFeeParams, "the fee collector must not be a module or blocked account")
		}
	}
	encoded, err := json.Marshal(params)
	if err != nil {
		return err
	}
	ctx.KVStore(k.storeKey).Set(types.KeyFeeParams, encoded)
	return nil
}

// maxFeeReleasesPerCollect bounds the commissions one MsgCollectOutboundFees
// pays; it examines at most maxFeeScansPerCollect held entries, so entries
// whose payout fails can never make it loop without bound.
const (
	maxFeeReleasesPerCollect = 100
	maxFeeScansPerCollect    = 2 * maxFeeReleasesPerCollect
	// feePayoutRetrySeconds defers a held commission whose payout failed,
	// so it does not stay at the head of the queue and block the others.
	feePayoutRetrySeconds int64 = 86400
)

// escrowOutboundFee records a commission the module account already holds,
// payable once types.OutboundFeeHoldSeconds have passed.
func (k Keeper) escrowOutboundFee(ctx sdk.Context, id [32]byte, fee sdkmath.Int) error {
	escrow := types.OutboundFeeEscrow{
		RequestId: types.HexID(id), Fee: fee.String(),
		MaturesUnix: ctx.BlockTime().Unix() + types.OutboundFeeHoldSeconds,
	}
	return k.setOutboundFeeEscrow(ctx, escrow)
}

func (k Keeper) setOutboundFeeEscrow(ctx sdk.Context, escrow types.OutboundFeeEscrow) error {
	if err := escrow.Validate(); err != nil {
		return err
	}
	id, err := escrow.ID()
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(escrow)
	if err != nil {
		return err
	}
	ctx.KVStore(k.storeKey).Set(types.OutboundFeeEscrowKey(escrow.MaturesUnix, id), encoded)
	return nil
}

// OutboundFeeEscrows returns every held commission, earliest maturity first.
func (k Keeper) OutboundFeeEscrows(ctx sdk.Context) ([]types.OutboundFeeEscrow, error) {
	iterator := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.KeyOutboundFeeEscrow)
	defer iterator.Close()
	var escrows []types.OutboundFeeEscrow
	for ; iterator.Valid(); iterator.Next() {
		var escrow types.OutboundFeeEscrow
		if err := json.Unmarshal(iterator.Value(), &escrow); err != nil {
			return nil, err
		}
		escrows = append(escrows, escrow)
	}
	return escrows, nil
}

// EscrowedOutboundFees is the total the module account holds for them.
func (k Keeper) EscrowedOutboundFees(ctx sdk.Context) (sdkmath.Int, error) {
	escrows, err := k.OutboundFeeEscrows(ctx)
	if err != nil {
		return sdkmath.Int{}, err
	}
	total := sdkmath.ZeroInt()
	for _, escrow := range escrows {
		fee, err := types.ParseAmount(escrow.Fee)
		if err != nil {
			return sdkmath.Int{}, err
		}
		total = total.Add(fee)
	}
	return total, nil
}

// ReleaseMaturedOutboundFees pays at most limit held commissions whose
// maturity is not after the block time to the fee collector in force now
// (so replacing a compromised collector redirects everything still held),
// and returns how many it paid and their total. With no collector set it
// pays nothing and the commissions stay held.
//
// A payout that fails does not stop the others: the entry is kept, deferred
// by feePayoutRetrySeconds and reported (bridge_outbound_fee_payout_failed).
// At most maxFeeScansPerCollect entries are examined.
func (k Keeper) ReleaseMaturedOutboundFees(ctx sdk.Context, limit int) (int, sdkmath.Int, error) {
	total := sdkmath.ZeroInt()
	if k.bankKeeper == nil {
		return 0, total, nil
	}
	params, err := k.GetFeeParams(ctx)
	if err != nil {
		return 0, total, err
	}
	if params.FeeCollector == "" {
		return 0, total, nil
	}
	collector, err := sdk.AccAddressFromBech32(params.FeeCollector)
	if err != nil {
		return 0, total, err
	}
	store := ctx.KVStore(k.storeKey)
	end := types.OutboundFeeEscrowKey(ctx.BlockTime().Unix()+1, [32]byte{})
	iterator := store.Iterator(types.KeyOutboundFeeEscrow, end)
	var keys [][]byte
	var escrows []types.OutboundFeeEscrow
	for ; iterator.Valid() && len(keys) < maxFeeScansPerCollect; iterator.Next() {
		var escrow types.OutboundFeeEscrow
		if err := json.Unmarshal(iterator.Value(), &escrow); err != nil {
			iterator.Close()
			return 0, total, err
		}
		keys = append(keys, append([]byte(nil), iterator.Key()...))
		escrows = append(escrows, escrow)
	}
	iterator.Close()
	paid := 0
	for i, escrow := range escrows {
		if paid >= limit {
			break
		}
		fee, err := types.ParseAmount(escrow.Fee)
		if err == nil {
			// Each payout in its own cache: a failure leaves no partial write.
			cache, write := ctx.CacheContext()
			if err = k.bankKeeper.SendCoinsFromModuleToAccount(cache, types.ModuleName, collector, sdk.NewCoins(sdk.NewCoin(k.nativeDenom, fee))); err == nil {
				write()
			}
		}
		store.Delete(keys[i])
		if err != nil {
			escrow.MaturesUnix = ctx.BlockTime().Unix() + feePayoutRetrySeconds
			if setErr := k.setOutboundFeeEscrow(ctx, escrow); setErr != nil {
				return 0, total, setErr
			}
			ctx.EventManager().EmitEvent(sdk.NewEvent("bridge_outbound_fee_payout_failed",
				sdk.NewAttribute("request_id", escrow.RequestId),
				sdk.NewAttribute("fee", escrow.Fee),
				sdk.NewAttribute("retry_unix", fmt.Sprintf("%d", escrow.MaturesUnix)),
				sdk.NewAttribute("error", err.Error()),
			))
			continue
		}
		paid++
		total = total.Add(fee)
		ctx.EventManager().EmitEvent(sdk.NewEvent("bridge_outbound_fee_collected",
			sdk.NewAttribute("request_id", escrow.RequestId),
			sdk.NewAttribute("fee", escrow.Fee),
			sdk.NewAttribute("fee_collector", params.FeeCollector),
		))
	}
	return paid, total, nil
}

// validateHeldFees checks imported held commissions: the bridge module
// account must hold at least their total, or a payout could never succeed.
func (k Keeper) validateHeldFees(ctx sdk.Context) error {
	held, err := k.EscrowedOutboundFees(ctx)
	if err != nil || !held.IsPositive() || k.bankKeeper == nil {
		return err
	}
	balance := k.bankKeeper.GetBalance(ctx, authtypes.NewModuleAddress(types.ModuleName), k.nativeDenom).Amount
	if balance.LT(held) {
		return errorsmod.Wrapf(types.ErrInvalidFeeParams, "the bridge module holds %s, less than the held commissions %s", balance, held)
	}
	return nil
}
