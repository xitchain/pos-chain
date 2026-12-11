package keeper

import (
	"encoding/binary"
	"math/big"
	"strings"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	errorsmod "cosmossdk.io/errors"
	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

var (
	ErrSettlementUnavailable    = types.ErrSettlementUnavailable
	ErrSettlementDirection      = types.ErrSettlementDirection
	ErrOutstandingLimitExceeded = types.ErrOutstandingLimitExceeded
	ErrInsufficientOutstanding  = types.ErrInsufficientOutstanding
	ErrMaximumSupplyExceeded    = types.ErrMaximumSupplyExceeded
	ErrBlockedDestination       = types.ErrBlockedDestination
)

func (k Keeper) OutstandingAmount(ctx sdk.Context) sdkmath.Int {
	value := ctx.KVStore(k.storeKey).Get(types.KeyOutstandingAmount)
	if len(value) == 0 {
		return sdkmath.ZeroInt()
	}
	return sdkmath.NewIntFromBigInt(new(big.Int).SetBytes(value))
}

func (k Keeper) setOutstandingAmount(ctx sdk.Context, amount sdkmath.Int) {
	if amount.IsZero() {
		ctx.KVStore(k.storeKey).Delete(types.KeyOutstandingAmount)
		return
	}
	ctx.KVStore(k.storeKey).Set(types.KeyOutstandingAmount, amount.BigInt().Bytes())
}

// SettleInbound mints the attested amount. The commission of the current
// fee parameters, floor(amount * fee_bps / 10000), goes to the fee collector
// and the rest to the recipient, in this state transition. Limits, the
// outstanding amount and the maximum supply count the whole attested amount,
// which is what the Cronos vault locked.
func (k Keeper) SettleInbound(ctx sdk.Context, config types.RouteConfig, attestation types.Attestation) error {
	_, err := k.settleInbound(ctx, config, attestation)
	return err
}

func (k Keeper) settleInbound(ctx sdk.Context, config types.RouteConfig, attestation types.Attestation) (types.Quote, error) {
	if k.bankKeeper == nil {
		return types.Quote{}, ErrSettlementUnavailable
	}
	if attestation.Direction != types.DirectionCronosToXitcoin {
		return types.Quote{}, ErrSettlementDirection
	}
	recipient, err := sdk.AccAddressFromBech32(strings.TrimSpace(attestation.Destination))
	if err != nil {
		return types.Quote{}, errorsmod.Wrap(types.ErrInvalidXitcoinDestination, err.Error())
	}
	if k.bankKeeper.BlockedAddr(recipient) {
		return types.Quote{}, ErrBlockedDestination
	}
	amount, err := types.ParseAmount(attestation.Amount)
	if err != nil {
		return types.Quote{}, err
	}
	fees, err := k.GetFeeParams(ctx)
	if err != nil {
		return types.Quote{}, err
	}
	quote, err := fees.InboundQuote(amount)
	if err != nil {
		return types.Quote{}, err
	}
	limits, err := config.Limits()
	if err != nil {
		return types.Quote{}, err
	}
	// SafeAdd: a sum beyond 256 bits exceeds every limit instead of panicking.
	nextOutstanding, err := k.OutstandingAmount(ctx).SafeAdd(amount)
	if err != nil || nextOutstanding.GT(limits.MaxOutstandingAmount) {
		return types.Quote{}, ErrOutstandingLimitExceeded
	}
	nextSupply, err := k.bankKeeper.GetSupply(ctx, k.nativeDenom).Amount.SafeAdd(amount)
	if err != nil || nextSupply.GT(k.maxSupply) {
		return types.Quote{}, ErrMaximumSupplyExceeded
	}
	if err := k.bankKeeper.MintCoins(ctx, types.ModuleName, sdk.NewCoins(sdk.NewCoin(k.nativeDenom, amount))); err != nil {
		return types.Quote{}, err
	}
	if err := k.bankKeeper.SendCoinsFromModuleToAccount(ctx, types.ModuleName, recipient, sdk.NewCoins(sdk.NewCoin(k.nativeDenom, quote.Net))); err != nil {
		return types.Quote{}, err
	}
	if err := k.payFee(ctx, fees, quote.Fee); err != nil {
		return types.Quote{}, err
	}
	k.setOutstandingAmount(ctx, nextOutstanding)
	return quote, nil
}

// payFee sends a commission held by the module to the fee collector.
func (k Keeper) payFee(ctx sdk.Context, fees types.FeeParams, fee sdkmath.Int) error {
	if !fee.IsPositive() {
		return nil
	}
	collector, err := sdk.AccAddressFromBech32(fees.FeeCollector)
	if err != nil {
		return errorsmod.Wrap(types.ErrInvalidFeeParams, "invalid fee collector address")
	}
	return k.bankKeeper.SendCoinsFromModuleToAccount(ctx, types.ModuleName, collector, sdk.NewCoins(sdk.NewCoin(k.nativeDenom, fee)))
}

func (k Keeper) InitiateOutboundTransfer(ctx sdk.Context, config types.RouteConfig, sender sdk.AccAddress, destination, amountText string) ([32]byte, uint64, error) {
	if k.bankKeeper == nil {
		return [32]byte{}, 0, ErrSettlementUnavailable
	}
	if err := k.RequireRouteAvailable(ctx, config); err != nil {
		return [32]byte{}, 0, err
	}
	cronosDestination, err := types.ValidateCronosDestination(destination)
	if err != nil {
		return [32]byte{}, 0, err
	}
	// The Cronos vault and XTC token contract can never receive a release:
	// refused here, before any limit is consumed or anything is burned.
	endpoints, err := k.GetCronosEndpoints(ctx)
	if err != nil {
		return [32]byte{}, 0, err
	}
	if err := endpoints.RefuseDestination(cronosDestination); err != nil {
		return [32]byte{}, 0, err
	}
	gross, err := types.ParseAmount(amountText)
	if err != nil {
		return [32]byte{}, 0, err
	}
	// The commission of the current fee parameters is fixed here, in the
	// transaction of the request: the record carries it, and the Cronos
	// release pays the net amount whatever the parameters become later.
	// It is held by the module (OutboundFeeEscrow), not paid at once.
	fees, err := k.GetFeeParams(ctx)
	if err != nil {
		return [32]byte{}, 0, err
	}
	quote, err := fees.OutboundQuote(gross)
	if err != nil {
		return [32]byte{}, 0, err
	}
	if !quote.Net.IsPositive() {
		return [32]byte{}, 0, errorsmod.Wrapf(types.ErrAmountBelowFee,
			"the commission is %s; the minimum outbound amount is %s", quote.Fee, quote.Minimum)
	}
	amount := quote.Net
	// Limits and the outstanding amount count the net amount: what is
	// burned here and what the Cronos vault releases.
	if err := k.checkAndRecordLimits(ctx, config, amount, outboundDailyUsagePrefix); err != nil {
		return [32]byte{}, 0, err
	}
	outstanding := k.OutstandingAmount(ctx)
	if amount.GT(outstanding) {
		return [32]byte{}, 0, ErrInsufficientOutstanding
	}
	if err := k.bankKeeper.SendCoinsFromAccountToModule(ctx, sender, types.ModuleName, sdk.NewCoins(sdk.NewCoin(k.nativeDenom, gross))); err != nil {
		return [32]byte{}, 0, err
	}
	if err := k.bankKeeper.BurnCoins(ctx, types.ModuleName, sdk.NewCoins(sdk.NewCoin(k.nativeDenom, amount))); err != nil {
		return [32]byte{}, 0, err
	}
	nonce := k.nextOutboundNonce(ctx)
	id := types.OutboundRequestID(config.RouteID, sender.String(), cronosDestination, amount, nonce)
	// The commission stays in the module account, held for this transfer,
	// and is paid to the collector only after types.OutboundFeeHoldSeconds.
	if quote.Fee.IsPositive() {
		if err := k.escrowOutboundFee(ctx, id, quote.Fee, fees.FeeCollector); err != nil {
			return [32]byte{}, 0, err
		}
	}
	k.setOutstandingAmount(ctx, outstanding.Sub(amount))
	// The record returned by the OutboundTransfer query: the net (burned and
	// released) amount, what the sender paid and the commission, and the
	// block height and hash of this transaction.
	if err := k.setOutboundTransfer(ctx, id, types.OutboundTransferRecord{
		RequestId:   types.HexID(id),
		RouteId:     config.RouteID,
		Sender:      sender.String(),
		Destination: cronosDestination.Hex(),
		Amount:      amount.String(),
		Nonce:       nonce,
		Height:      ctx.BlockHeight(),
		TxHash:      types.TxHash(ctx.TxBytes()),
		GrossAmount: gross.String(),
		FeeAmount:   quote.Fee.String(),
	}); err != nil {
		return [32]byte{}, 0, err
	}
	return id, nonce, nil
}

func (k Keeper) nextOutboundNonce(ctx sdk.Context) uint64 {
	store := ctx.KVStore(k.storeKey)
	value := store.Get(types.KeyOutboundNonce)
	var current uint64
	if len(value) == 8 {
		current = binary.BigEndian.Uint64(value)
	}
	next := current + 1
	encoded := make([]byte, 8)
	binary.BigEndian.PutUint64(encoded, next)
	store.Set(types.KeyOutboundNonce, encoded)
	return next
}
