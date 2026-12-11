package keeper

import (
	"crypto/ecdsa"
	"errors"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

func guardianPauseMsg(t *testing.T, config types.RouteConfig, guardian *ecdsa.PrivateKey, nonce uint64, expires int64) *types.MsgEmergencyPauseRoute {
	t.Helper()
	action := types.GuardianPauseAction{RouteID: config.RouteID, Nonce: nonce, ExpiresUnix: expires}
	digest, err := types.GuardianPauseDigest(action, testChainID)
	if err != nil {
		t.Fatal(err)
	}
	signature, err := crypto.Sign(digest.Bytes(), guardian)
	if err != nil {
		t.Fatal(err)
	}
	return &types.MsgEmergencyPauseRoute{Submitter: sdk.AccAddress(make([]byte, 20)).String(), RouteId: config.RouteID, Nonce: nonce, ExpiresUnix: expires, GuardianSignature: signature}
}

// deliverIsolated runs a message on a cached context and commits its writes
// only when it succeeds, as DeliverTx does.
func deliverIsolated(ctx sdk.Context, run func(sdk.Context) error) error {
	cached, write := ctx.CacheContext()
	if err := run(cached); err != nil {
		return err
	}
	write()
	return nil
}

func resumeRoute(t *testing.T, ctx sdk.Context, k Keeper, keys []*ecdsa.PrivateKey, nonce uint64) {
	t.Helper()
	config, found, err := k.GetRouteConfig(ctx)
	if err != nil || !found {
		t.Fatalf("no route to resume: %v", err)
	}
	payloadHash, err := RouteStatePayloadHash(config, RouteState{Paused: false})
	if err != nil {
		t.Fatal(err)
	}
	now := ctx.BlockTime().Unix()
	action := types.ControlAction{RouteID: config.RouteID, Action: types.ActionResumeRoute, PayloadHash: common.BytesToHash(payloadHash[:]).Hex(), Nonce: nonce, NotBeforeUnix: now - 10, ExpiresUnix: now + 3600}
	msg := &types.MsgResumeRoute{Submitter: sdk.AccAddress(make([]byte, 20)).String(), RouteId: config.RouteID, Nonce: nonce, NotBeforeUnix: action.NotBeforeUnix, ExpiresUnix: action.ExpiresUnix, Signatures: signControl(t, action, keys)}
	if _, err := NewMsgServer(k).ResumeRoute(ctx, msg); err != nil {
		t.Fatalf("resume rejected: %v", err)
	}
}

// Audit finding: a pause submitted while the route was already paused failed,
// so its ID was not recorded and its signed bytes (public in the failed
// transaction) could pause the route again after a resume. It now succeeds as
// a no-op that consumes the ID.
func TestGuardianPauseOnPausedRouteConsumesItsID(t *testing.T) {
	ctx, k, config, keys, guardian := controlServerSetup(t)
	server := NewMsgServer(k)
	now := ctx.BlockTime().Unix()
	first := guardianPauseMsg(t, config, guardian, 1, now+3600)
	second := guardianPauseMsg(t, config, guardian, 2, now+3600)

	if err := deliverIsolated(ctx, func(c sdk.Context) error { _, err := server.EmergencyPauseRoute(c, first); return err }); err != nil {
		t.Fatalf("first pause rejected: %v", err)
	}
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	if err := deliverIsolated(ctx, func(c sdk.Context) error { _, err := server.EmergencyPauseRoute(c, second); return err }); err != nil {
		t.Fatalf("pause of a paused route must succeed as a no-op: %v", err)
	}
	if event := findEvent(t, ctx.EventManager().Events(), "bridge_route_paused"); event["already_paused"] != "true" {
		t.Fatalf("no-op pause event %v", event)
	}
	if got := len(k.ProcessedGuardianPauses(ctx)); got != 2 {
		t.Fatalf("%d pause IDs consumed, want 2", got)
	}

	resumeRoute(t, ctx, k, keys, 1)
	for name, msg := range map[string]*types.MsgEmergencyPauseRoute{"first": first, "second": second} {
		err := deliverIsolated(ctx, func(c sdk.Context) error { _, err := server.EmergencyPauseRoute(c, msg); return err })
		if !errors.Is(err, ErrControlActionProcessed) {
			t.Fatalf("%s pause replayed after resume: %v", name, err)
		}
	}
	if err := k.RequireRouteAvailable(ctx, config); err != nil {
		t.Fatalf("route paused by a replay: %v", err)
	}
}

func TestGuardianPauseExpiryIsBoundedTo24Hours(t *testing.T) {
	ctx, k, config, _, guardian := controlServerSetup(t)
	server := NewMsgServer(k)
	now := ctx.BlockTime().Unix()
	far := guardianPauseMsg(t, config, guardian, 1, now+types.MaxGuardianPauseWindowSeconds+1)
	err := deliverIsolated(ctx, func(c sdk.Context) error { _, err := server.EmergencyPauseRoute(c, far); return err })
	if !errors.Is(err, types.ErrInvalidGuardianPause) {
		t.Fatalf("pause expiring more than 24 h ahead: %v", err)
	}
	if len(k.ProcessedGuardianPauses(ctx)) != 0 {
		t.Fatal("refused pause consumed its ID")
	}
	// The same signed pause becomes usable once its expiry is within 24 h.
	later := ctx.WithBlockTime(ctx.BlockTime().Add(2e9))
	if err := deliverIsolated(later, func(c sdk.Context) error { _, err := server.EmergencyPauseRoute(c, far); return err }); err != nil {
		t.Fatalf("pause within the window rejected: %v", err)
	}
	edge := guardianPauseMsg(t, config, guardian, 2, now+types.MaxGuardianPauseWindowSeconds)
	if err := deliverIsolated(ctx, func(c sdk.Context) error { _, err := server.EmergencyPauseRoute(c, edge); return err }); err != nil {
		t.Fatalf("pause expiring exactly 24 h ahead rejected: %v", err)
	}
}

// Audit finding (info): the guardian pause re-validated the whole stored
// configuration, so a configuration that a later release rejects blocked the
// emergency pause too.
func TestGuardianPauseDoesNotNeedAFullyValidConfiguration(t *testing.T) {
	ctx, k, config, _, guardian := controlServerSetup(t)
	stored := config
	stored.DailyLimit = "010" // rejected by the canonical amount rule
	encoded := []byte(`{"route_id":"` + stored.RouteID + `","bridge_signers":["` + stored.BridgeSigners[0] + `","` + stored.BridgeSigners[1] + `","` + stored.BridgeSigners[2] + `"],"guardian":"` + stored.Guardian + `","max_transfer_amount":"10","daily_limit":"010","max_outstanding_amount":"1000","enabled":true}`)
	ctx.KVStore(k.storeKey).Set(routeConfigKey, encoded)
	if _, _, err := k.GetRouteConfig(ctx); err == nil {
		t.Fatal("fixture: the stored configuration should fail validation")
	}
	msg := guardianPauseMsg(t, config, guardian, 1, ctx.BlockTime().Unix()+600)
	if _, err := NewMsgServer(k).EmergencyPauseRoute(ctx, msg); err != nil {
		t.Fatalf("pause blocked by an unrelated configuration field: %v", err)
	}
	if state, err := k.GetRouteState(ctx); err != nil || !state.Paused {
		t.Fatalf("route not paused: %+v %v", state, err)
	}

	// The guardian itself must still be a valid address, and only its
	// signature is accepted.
	other, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewMsgServer(k).EmergencyPauseRoute(ctx, guardianPauseMsg(t, config, other, 2, ctx.BlockTime().Unix()+600)); err == nil {
		t.Fatal("pause signed by another key accepted")
	}
	broken := []byte(`{"route_id":"` + stored.RouteID + `","guardian":" ` + stored.Guardian + `"}`)
	ctx.KVStore(k.storeKey).Set(routeConfigKey, broken)
	if _, err := NewMsgServer(k).EmergencyPauseRoute(ctx, guardianPauseMsg(t, config, guardian, 3, ctx.BlockTime().Unix()+600)); !errors.Is(err, types.ErrInvalidRouteConfig) {
		t.Fatalf("pause with an unusable guardian: %v", err)
	}
}

func TestGuardianPauseIDsSurviveExportAndImport(t *testing.T) {
	ctx, k, config, keys, guardian := controlServerSetup(t)
	server := NewMsgServer(k)
	msg := guardianPauseMsg(t, config, guardian, 7, ctx.BlockTime().Unix()+3600)
	if _, err := server.EmergencyPauseRoute(ctx, msg); err != nil {
		t.Fatal(err)
	}
	exported := k.ExportGenesis(ctx)
	if len(exported.ProcessedGuardianPauses) != 1 {
		t.Fatalf("exported pause IDs %v", exported.ProcessedGuardianPauses)
	}
	if err := exported.Validate(); err != nil {
		t.Fatal(err)
	}

	key := storetypes.NewKVStoreKey(types.StoreKey)
	imported := testContext(key, storetypes.NewTransientStoreKey("bridge_pause_import_test")).WithBlockTime(ctx.BlockTime())
	k2 := NewKeeper(key)
	k2.InitGenesis(imported, exported)
	resumeRoute(t, imported, k2, keys, exported.ControlNonce+1)
	if _, err := NewMsgServer(k2).EmergencyPauseRoute(imported, msg); !errors.Is(err, ErrControlActionProcessed) {
		t.Fatalf("pause replayed after export, import and resume: %v", err)
	}
}

func TestGenesisRejectsNonCanonicalGuardianPauseIDs(t *testing.T) {
	config := keeperRouteConfig()
	id := "0x" + common.Bytes2Hex(make([]byte, 32))
	for name, ids := range map[string][]string{
		"upper case": {"0x" + "AB" + id[4:]},
		"no prefix":  {id[2:]},
		"duplicate":  {id, id},
		"short":      {"0x1234"},
	} {
		state := types.GenesisState{RouteConfig: &config, ProcessedGuardianPauses: ids}
		if err := state.Validate(); err == nil {
			t.Fatalf("%s pause IDs accepted", name)
		}
	}
	if err := (types.GenesisState{ProcessedGuardianPauses: []string{id}}).Validate(); err == nil {
		t.Fatal("pause IDs without a route accepted")
	}
}
