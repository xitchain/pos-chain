package keeper

import (
	"encoding/json"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"
)

// SetCronosEndpoints stores validated Cronos endpoints; empty endpoints
// delete the entry. Only genesis and chain upgrades call it: no message can
// change them.
func (k Keeper) SetCronosEndpoints(ctx sdk.Context, endpoints types.CronosEndpoints) error {
	if err := endpoints.Validate(); err != nil {
		return err
	}
	store := ctx.KVStore(k.storeKey)
	if endpoints.IsEmpty() {
		store.Delete(types.KeyCronosEndpoints)
		return nil
	}
	encoded, err := json.Marshal(endpoints)
	if err != nil {
		return err
	}
	store.Set(types.KeyCronosEndpoints, encoded)
	return nil
}

// GetCronosEndpoints returns the stored Cronos endpoints, or empty endpoints.
func (k Keeper) GetCronosEndpoints(ctx sdk.Context) (types.CronosEndpoints, error) {
	value := ctx.KVStore(k.storeKey).Get(types.KeyCronosEndpoints)
	if len(value) == 0 {
		return types.CronosEndpoints{}, nil
	}
	var endpoints types.CronosEndpoints
	if err := json.Unmarshal(value, &endpoints); err != nil {
		return types.CronosEndpoints{}, err
	}
	if err := endpoints.Validate(); err != nil {
		return types.CronosEndpoints{}, err
	}
	return endpoints, nil
}
