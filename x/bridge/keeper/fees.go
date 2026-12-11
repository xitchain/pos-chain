package keeper

import (
	"encoding/json"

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

// maxFeeReleasesPerTransfer bounds the matured commissions a bridge
// transfer pays out on its way; MsgCollectOutboundFees pays up to
// maxFeeReleasesPerCollect.
const (
	maxFeeReleasesPerTransfer = 8
	maxFeeReleasesPerCollect  = 100
)

// escrowOutboundFee records a commission the module account already holds,
// payable to the current collector once types.OutboundFeeHoldSeconds have
// passed.
func (k Keeper) escrowOutboundFee(ctx sdk.Context, id [32]byte, fee sdkmath.Int, collector string) error {
	escrow := types.OutboundFeeEscrow{
		RequestId: types.HexID(id), Fee: fee.String(), FeeCollector: collector,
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

// ReleaseMaturedOutboundFees pays at most limit commissions whose maturity
// is not after the block time to their collectors, and returns how many it
// paid and their total.
func (k Keeper) ReleaseMaturedOutboundFees(ctx sdk.Context, limit int) (int, sdkmath.Int, error) {
	total := sdkmath.ZeroInt()
	if k.bankKeeper == nil {
		return 0, total, nil
	}
	store := ctx.KVStore(k.storeKey)
	end := types.OutboundFeeEscrowKey(ctx.BlockTime().Unix()+1, [32]byte{})
	iterator := store.Iterator(types.KeyOutboundFeeEscrow, end)
	var keys [][]byte
	var escrows []types.OutboundFeeEscrow
	for ; iterator.Valid() && len(keys) < limit; iterator.Next() {
		var escrow types.OutboundFeeEscrow
		if err := json.Unmarshal(iterator.Value(), &escrow); err != nil {
			iterator.Close()
			return 0, total, err
		}
		keys = append(keys, append([]byte(nil), iterator.Key()...))
		escrows = append(escrows, escrow)
	}
	iterator.Close()
	for i, escrow := range escrows {
		fee, err := types.ParseAmount(escrow.Fee)
		if err != nil {
			return 0, total, err
		}
		collector, err := sdk.AccAddressFromBech32(escrow.FeeCollector)
		if err != nil {
			return 0, total, err
		}
		if err := k.bankKeeper.SendCoinsFromModuleToAccount(ctx, types.ModuleName, collector, sdk.NewCoins(sdk.NewCoin(k.nativeDenom, fee))); err != nil {
			return 0, total, err
		}
		store.Delete(keys[i])
		total = total.Add(fee)
		ctx.EventManager().EmitEvent(sdk.NewEvent("bridge_outbound_fee_collected",
			sdk.NewAttribute("request_id", escrow.RequestId),
			sdk.NewAttribute("fee", escrow.Fee),
			sdk.NewAttribute("fee_collector", escrow.FeeCollector),
		))
	}
	return len(escrows), total, nil
}

// releaseMaturedFeesQuietly pays matured commissions on the way of a bridge
// transfer. A failure never fails the transfer: the payments are dropped
// and stay held for the next transfer or MsgCollectOutboundFees.
func (k Keeper) releaseMaturedFeesQuietly(ctx sdk.Context) {
	cache, write := ctx.CacheContext()
	if _, _, err := k.ReleaseMaturedOutboundFees(cache, maxFeeReleasesPerTransfer); err == nil {
		write()
	}
}
