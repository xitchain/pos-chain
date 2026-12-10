package keeper

import (
	"errors"
	"math/big"
	"reflect"
	"testing"
	"time"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	sdkmath "cosmossdk.io/math"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

func (f queryFixture) burn(amount string) error {
	_, err := f.msgs.InitiateOutboundTransfer(f.ctx, &types.MsgInitiateOutboundTransfer{
		Sender: sdk.AccAddress(make([]byte, 20)).String(), RouteId: liveRouteID,
		Destination: "0x00000000000000000000000000000000000000c5", Amount: amount,
	})
	return err
}

// Audit finding: mints and burns shared one daily bucket, so anyone with
// enough capital could exhaust the daily limit in one direction and block the
// other direction every day. Each direction now has its own bucket.
func TestDailyLimitIsSeparatePerDirection(t *testing.T) {
	f := newQueryFixture(t) // daily limit 150, max transfer 100
	for i, amount := range []string{"100", "50"} {
		if _, err := f.msgs.SubmitAttestation(f.ctx, f.submission(t, byte(0xd0+i), amount, f.keys[0], f.keys[1])); err != nil {
			t.Fatalf("mint %s rejected: %v", amount, err)
		}
	}
	if _, err := f.msgs.SubmitAttestation(f.ctx, f.submission(t, 0xdf, "1", f.keys[0], f.keys[1])); !errors.Is(err, ErrDailyLimitExceeded) {
		t.Fatalf("mint beyond the inbound daily limit: %v", err)
	}
	// The exhausted inbound limit does not block burns.
	for _, amount := range []string{"100", "50"} {
		if err := f.burn(amount); err != nil {
			t.Fatalf("burn %s blocked after the inbound limit was used: %v", amount, err)
		}
	}
	if err := f.burn("1"); !errors.Is(err, ErrDailyLimitExceeded) {
		t.Fatalf("burn beyond the outbound daily limit: %v", err)
	}
	if in, out := f.keeper.DailyUsage(f.ctx, liveRouteID), f.keeper.OutboundDailyUsage(f.ctx, liveRouteID); in.Int64() != 150 || out.Int64() != 150 {
		t.Fatalf("inbound usage %s, outbound usage %s", in, out)
	}
	// The next UTC day starts new buckets in both directions.
	f.ctx = f.ctx.WithBlockTime(f.ctx.BlockTime().Add(24 * time.Hour))
	if err := f.keeper.CheckAndRecordLimits(f.ctx, f.config, "100"); err != nil {
		t.Fatalf("next-day mint rejected: %v", err)
	}
	if _, err := f.msgs.SubmitAttestation(f.ctx.WithBlockTime(f.ctx.BlockTime().Add(-24*time.Hour)), f.submission(t, 0xde, "1", f.keys[0], f.keys[1])); !errors.Is(err, ErrDailyLimitExceeded) {
		t.Fatalf("the earlier day's bucket was changed: %v", err)
	}
	if err := f.burn("1"); err == nil || errors.Is(err, ErrDailyLimitExceeded) {
		t.Fatalf("next-day burn: %v (only the outstanding amount, now 0, may refuse it)", err)
	}
}

// The store before consensus version 2 has one combined bucket (0x03) per
// day. The migration keeps it as the inbound usage and copies the bucket of
// the upgrade day into the outbound bucket, so neither direction can go
// beyond its limit on the upgrade day.
func TestMigrateSplitDailyUsage(t *testing.T) {
	f := newQueryFixture(t)
	store := f.ctx.KVStore(f.keeper.storeKey)
	today := UTCDay(f.ctx.BlockTime().Unix())
	store.Set(dailyUsageKeyForDay(liveRouteID, today-1), big.NewInt(150).Bytes())
	store.Set(dailyUsageKeyForDay(liveRouteID, today), big.NewInt(120).Bytes()) // mints and burns together

	if err := f.keeper.Migrate1to2(f.ctx); err != nil {
		t.Fatal(err)
	}
	if in, out := f.keeper.DailyUsage(f.ctx, liveRouteID), f.keeper.OutboundDailyUsage(f.ctx, liveRouteID); in.Int64() != 120 || out.Int64() != 120 {
		t.Fatalf("after the migration: inbound %s, outbound %s", in, out)
	}
	if store.Has(usageKeyForDay(outboundDailyUsagePrefix, liveRouteID, today-1)) {
		t.Fatal("the migration copied a bucket of an earlier day")
	}
	// Idempotent: a burn after the migration is not overwritten by a rerun.
	if _, err := f.msgs.SubmitAttestation(f.ctx, f.submission(t, 0xd0, "30", f.keys[0], f.keys[1])); err != nil {
		t.Fatalf("mint within the remaining inbound limit: %v", err)
	}
	if err := f.burn("30"); err != nil {
		t.Fatalf("burn within the remaining outbound limit: %v", err)
	}
	if err := f.burn("1"); !errors.Is(err, ErrDailyLimitExceeded) {
		t.Fatalf("burn beyond the migrated outbound usage: %v", err)
	}
	f.keeper.MigrateSplitDailyUsage(f.ctx)
	if out := f.keeper.OutboundDailyUsage(f.ctx, liveRouteID); out.Int64() != 150 {
		t.Fatalf("rerun changed the outbound usage to %s", out)
	}

	// Without usage on the upgrade day, or without a route, nothing is written.
	empty := newQueryFixture(t)
	empty.keeper.MigrateSplitDailyUsage(empty.ctx)
	if _, _, found := empty.keeper.LatestOutboundDailyUsage(empty.ctx, liveRouteID); found {
		t.Fatal("migration wrote an outbound bucket without usage")
	}
}

func TestGenesisRejectsInvalidOutboundDailyUsage(t *testing.T) {
	config := keeperRouteConfig()
	for name, usage := range map[string]types.DailyUsage{"padded zero": {UTCDay: 1, Amount: "00"}, "negative": {UTCDay: 1, Amount: "-1"}, "non canonical": {UTCDay: 1, Amount: "010"}} {
		state := types.GenesisState{RouteConfig: &config, OutboundDailyUsage: &usage}
		if err := state.Validate(); err == nil {
			t.Fatalf("%s outbound usage accepted", name)
		}
	}
	later := types.GenesisState{RouteConfig: &config, OutboundDailyUsage: &types.DailyUsage{UTCDay: 20834, Amount: "1"}}
	if err := later.ValidateForChain(testChainID, time.Unix(queryBlockUnix, 0)); err == nil {
		t.Fatal("outbound usage later than the genesis time accepted")
	}
	if err := (types.GenesisState{OutboundDailyUsage: &types.DailyUsage{UTCDay: 1, Amount: "1"}}).Validate(); err == nil {
		t.Fatal("outbound usage without a route accepted")
	}
}

// Review finding: a genesis exported before the split (only the combined
// daily_usage) gave the outbound direction its full limit again when imported
// on the same day. The import now copies it into the outbound bucket, as the
// store migration does.
func TestPreSplitGenesisImportCountsTheCombinedUsageForBothDirections(t *testing.T) {
	f := newQueryFixture(t)
	day := UTCDay(f.ctx.BlockTime().Unix())
	legacy := types.GenesisState{RouteConfig: &f.config, OutstandingAmount: "300", DailyUsage: &types.DailyUsage{UTCDay: day, Amount: "150"}}
	if err := legacy.Validate(); err != nil {
		t.Fatal(err)
	}
	key := storetypes.NewKVStoreKey(types.StoreKey)
	ctx := testContext(key, storetypes.NewTransientStoreKey("bridge_legacy_genesis_import")).WithBlockTime(f.ctx.BlockTime())
	k := NewKeeper(key)
	k.InitGenesis(ctx, legacy)
	if in, out := k.DailyUsage(ctx, liveRouteID), k.OutboundDailyUsage(ctx, liveRouteID); in.Int64() != 150 || out.Int64() != 150 {
		t.Fatalf("after a pre-split import: inbound %s, outbound %s", in, out)
	}
	if err := k.checkAndRecordLimits(ctx, f.config, sdkmath.NewInt(1), outboundDailyUsagePrefix); !errors.Is(err, ErrDailyLimitExceeded) {
		t.Fatalf("burn beyond the combined usage of the day: %v", err)
	}
}

// An export of this version with mints but no burn on the day carries
// outbound_daily_usage "0", so its import does not copy the inbound usage to
// the outbound bucket, and a second export is identical.
func TestExportWithoutBurnsKeepsTheOutboundLimit(t *testing.T) {
	f := newQueryFixture(t)
	if _, err := f.msgs.SubmitAttestation(f.ctx, f.submission(t, 0xc1, "60", f.keys[0], f.keys[1])); err != nil {
		t.Fatal(err)
	}
	exported := f.keeper.ExportGenesis(f.ctx)
	day := UTCDay(f.ctx.BlockTime().Unix())
	if exported.OutboundDailyUsage == nil || *exported.OutboundDailyUsage != (types.DailyUsage{UTCDay: day, Amount: "0"}) {
		t.Fatalf("exported outbound usage %+v", exported.OutboundDailyUsage)
	}
	if err := exported.Validate(); err != nil {
		t.Fatal(err)
	}
	key := storetypes.NewKVStoreKey(types.StoreKey)
	ctx := testContext(key, storetypes.NewTransientStoreKey("bridge_no_burn_import")).WithBlockTime(f.ctx.BlockTime())
	k := NewKeeper(key)
	k.InitGenesis(ctx, exported)
	if in, out := k.DailyUsage(ctx, liveRouteID), k.OutboundDailyUsage(ctx, liveRouteID); in.Int64() != 60 || out.Sign() != 0 {
		t.Fatalf("after the import: inbound %s, outbound %s", in, out)
	}
	if again := k.ExportGenesis(ctx); !reflect.DeepEqual(again.OutboundDailyUsage, exported.OutboundDailyUsage) || !reflect.DeepEqual(again.DailyUsage, exported.DailyUsage) {
		t.Fatalf("re-export changed the usage: %+v %+v", again.DailyUsage, again.OutboundDailyUsage)
	}
}
