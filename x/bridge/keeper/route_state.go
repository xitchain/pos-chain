package keeper

import (
	"encoding/json"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

var (
	ErrRoutePaused        = types.ErrRoutePaused
	ErrRouteAlreadyPaused = types.ErrRouteAlreadyPaused
)

var (
	routeStateKey        = types.KeyRouteState
	processedPausePrefix = []byte{0x06}
)

// RouteState is deliberately narrow. The guardian can only set Paused=true.
type RouteState struct {
	Paused bool `json:"paused"`
}

func (k Keeper) GetRouteState(ctx sdk.Context) (RouteState, error) {
	value := ctx.KVStore(k.storeKey).Get(routeStateKey)
	if len(value) == 0 {
		return RouteState{}, nil
	}
	var state RouteState
	if err := json.Unmarshal(value, &state); err != nil {
		return RouteState{}, err
	}
	return state, nil
}

func (k Keeper) RequireRouteAvailable(ctx sdk.Context, config types.RouteConfig) error {
	if err := config.Validate(); err != nil {
		return err
	}
	if !config.Enabled {
		return ErrRouteDisabled
	}
	state, err := k.GetRouteState(ctx)
	if err != nil {
		return err
	}
	if state.Paused {
		return ErrRoutePaused
	}
	return nil
}

// PauseRoute records a guardian-authorised suspension and nothing else.
//
// It needs only the route ID and the guardian of config (see
// types.ValidateGuardianPauseKey), not a configuration that passes every
// current validation rule. The expiry must lie within
// types.MaxGuardianPauseWindowSeconds of the block time.
//
// A valid pause of a route that is already paused succeeds without changing
// the route and still consumes its pause ID. A failed transaction reverts
// every write, so refusing it would leave the ID unconsumed and its signed
// bytes, visible in the failed transaction, replayable after a resume.
// alreadyPaused reports that case.
func (k Keeper) PauseRoute(ctx sdk.Context, config types.RouteConfig, action types.GuardianPauseAction, signature []byte) error {
	_, err := k.pauseRoute(ctx, config, action, signature)
	return err
}

func (k Keeper) pauseRoute(ctx sdk.Context, config types.RouteConfig, action types.GuardianPauseAction, signature []byte) (alreadyPaused bool, err error) {
	if err := types.ValidateGuardianPauseKey(config.RouteID, config.Guardian); err != nil {
		return false, err
	}
	if action.RouteID != config.RouteID {
		return false, types.ErrGuardianPauseRouteMismatch
	}
	if err := action.Validate(); err != nil {
		return false, err
	}
	if err := action.ValidateWindow(ctx.BlockTime().Unix()); err != nil {
		return false, err
	}
	id, err := action.ID(ctx.ChainID())
	if err != nil {
		return false, err
	}
	store := ctx.KVStore(k.storeKey)
	if store.Has(processedPauseKey(id)) {
		return false, ErrControlActionProcessed
	}
	if _, err := types.VerifyGuardianPause(action, ctx.ChainID(), config.Guardian, signature); err != nil {
		return false, err
	}
	// An unreadable route state is overwritten: pausing must not depend on it.
	state, err := k.GetRouteState(ctx)
	alreadyPaused = err == nil && state.Paused
	if !alreadyPaused {
		encoded, err := json.Marshal(RouteState{Paused: true})
		if err != nil {
			return false, err
		}
		store.Set(routeStateKey, encoded)
	}
	store.Set(processedPauseKey(id), []byte{1})
	return alreadyPaused, nil
}

// unvalidatedRouteConfig reads the stored route configuration for a guardian
// pause. Unlike GetRouteConfig it does not apply the full configuration
// validation: a pause needs only the route ID and the guardian, which
// PauseRoute checks.
func (k Keeper) unvalidatedRouteConfig(ctx sdk.Context) (types.RouteConfig, bool, error) {
	value := ctx.KVStore(k.storeKey).Get(routeConfigKey)
	if len(value) == 0 {
		return types.RouteConfig{}, false, nil
	}
	var config types.RouteConfig
	if err := json.Unmarshal(value, &config); err != nil {
		return types.RouteConfig{}, false, err
	}
	return config, true, nil
}

// ProcessedGuardianPauses returns the consumed guardian pause IDs in store
// order.
func (k Keeper) ProcessedGuardianPauses(ctx sdk.Context) [][32]byte {
	iterator := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), processedPausePrefix)
	defer iterator.Close()
	var ids [][32]byte
	for ; iterator.Valid(); iterator.Next() {
		key := iterator.Key()
		if len(key) != len(processedPausePrefix)+32 {
			continue
		}
		var id [32]byte
		copy(id[:], key[len(processedPausePrefix):])
		ids = append(ids, id)
	}
	return ids
}

func (k Keeper) markGuardianPauseProcessed(ctx sdk.Context, id [32]byte) {
	ctx.KVStore(k.storeKey).Set(processedPauseKey(id), []byte{1})
}

func processedPauseKey(id [32]byte) []byte {
	key := make([]byte, len(processedPausePrefix)+len(id))
	copy(key, processedPausePrefix)
	copy(key[len(processedPausePrefix):], id[:])
	return key
}
