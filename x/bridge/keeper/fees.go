package keeper

import (
	"encoding/json"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	errorsmod "cosmossdk.io/errors"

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
