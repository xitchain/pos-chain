package keeper

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Migrate1to2 moves the bridge store from consensus version 1 to 2: the
// daily limit becomes one bucket per direction (see MigrateSplitDailyUsage).
// It runs in the xitcoin-bridge-hardening-v3 upgrade.
func (k Keeper) Migrate1to2(ctx sdk.Context) error {
	k.MigrateSplitDailyUsage(ctx)
	return nil
}

// MigrateSplitDailyUsage prepares the separate inbound and outbound daily
// buckets. Before version 2 the bucket under prefix 0x03 counted mints and
// burns of a UTC day together, and the migration cannot tell how much of it
// was minted and how much burned. It therefore keeps that value as the
// inbound usage (prefix 0x03 is now the inbound bucket) and also copies the
// bucket of the upgrade's UTC day into the outbound bucket (prefix 0x0d).
// For the rest of that day each direction is counted from the combined usage,
// never from less than its real usage, so no direction can exceed its daily
// limit on the upgrade day. Buckets of earlier days are never read again and
// are left unchanged. The migration is idempotent and writes nothing
// without a route, without block time, or when the day has no usage.
func (k Keeper) MigrateSplitDailyUsage(ctx sdk.Context) {
	config, found, err := k.unvalidatedRouteConfig(ctx)
	if err != nil || !found || ctx.BlockTime().Unix() <= 0 {
		return
	}
	day := UTCDay(ctx.BlockTime().Unix())
	store := ctx.KVStore(k.storeKey)
	combined := store.Get(dailyUsageKeyForDay(config.RouteID, day))
	if len(combined) == 0 {
		return
	}
	outbound := usageKeyForDay(outboundDailyUsagePrefix, config.RouteID, day)
	if store.Has(outbound) {
		return
	}
	store.Set(outbound, combined)
}
