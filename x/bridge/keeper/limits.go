package keeper

import (
	"crypto/sha256"
	"encoding/binary"
	"math/big"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

var (
	ErrRouteDisabled         = types.ErrRouteDisabled
	ErrTransferLimitExceeded = types.ErrTransferLimitExceeded
	ErrDailyLimitExceeded    = types.ErrDailyLimitExceeded
)

// Daily usage buckets. Inbound mints and outbound burns are counted in
// separate buckets, each limited by the route's daily_limit, so transfers in
// one direction can never exhaust the other direction's limit. The inbound
// bucket keeps the original prefix 0x03: before this separation it counted
// both directions, and its value is kept as the inbound usage (see
// MigrateSplitDailyUsage).
var (
	dailyUsagePrefix         = types.KeyInboundDailyUsagePrefix
	outboundDailyUsagePrefix = types.KeyOutboundDailyUsagePrefix
)

// CheckAndRecordLimits checks and records an inbound mint against the
// per-transfer limit and the inbound daily bucket. It uses the block
// timestamp, not relayer or user time. The write participates in the
// surrounding transaction and rolls back with it. amountText and the route
// limits are parsed with types.ParseAmount, the parser used for minting and
// burning, so the amount counted here is always the amount that is minted.
func (k Keeper) CheckAndRecordLimits(ctx sdk.Context, config types.RouteConfig, amountText string) error {
	if err := k.RequireRouteAvailable(ctx, config); err != nil {
		return err
	}
	amount, err := types.ParseAmount(amountText)
	if err != nil {
		return err
	}
	return k.checkAndRecordLimits(ctx, config, amount, dailyUsagePrefix)
}

func (k Keeper) checkAndRecordLimits(ctx sdk.Context, config types.RouteConfig, amount sdkmath.Int, prefix []byte) error {
	limits, err := config.Limits()
	if err != nil {
		return err
	}
	if !amount.IsPositive() {
		return types.ErrNonCanonicalAmount
	}
	if amount.GT(limits.MaxTransferAmount) {
		return ErrTransferLimitExceeded
	}

	key := usageKeyForDay(prefix, config.RouteID, UTCDay(ctx.BlockTime().Unix()))
	used := new(big.Int).SetBytes(ctx.KVStore(k.storeKey).Get(key))
	next := new(big.Int).Add(used, amount.BigInt())
	if next.Cmp(limits.DailyLimit.BigInt()) > 0 {
		return ErrDailyLimitExceeded
	}
	ctx.KVStore(k.storeKey).Set(key, next.Bytes())
	return nil
}

// DailyUsage returns the inbound (mint) usage of the UTC day of the block.
func (k Keeper) DailyUsage(ctx sdk.Context, routeID string) *big.Int {
	return new(big.Int).SetBytes(ctx.KVStore(k.storeKey).Get(dailyUsageKey(routeID, ctx.BlockTime().Unix())))
}

// OutboundDailyUsage returns the outbound (burn) usage of the UTC day of the
// block.
func (k Keeper) OutboundDailyUsage(ctx sdk.Context, routeID string) *big.Int {
	key := usageKeyForDay(outboundDailyUsagePrefix, routeID, UTCDay(ctx.BlockTime().Unix()))
	return new(big.Int).SetBytes(ctx.KVStore(k.storeKey).Get(key))
}

func dailyUsageKey(routeID string, unixTime int64) []byte {
	return dailyUsageKeyForDay(routeID, UTCDay(unixTime))
}

// UTCDay returns the day of the daily-limit bucket of a Unix time (see
// types.UTCDay).
func UTCDay(unixTime int64) uint64 {
	return types.UTCDay(unixTime)
}

// dailyUsageKeyForDay is the inbound bucket key 0x03 || sha256(route ID) ||
// big-endian UTC day.
func dailyUsageKeyForDay(routeID string, day uint64) []byte {
	return usageKeyForDay(dailyUsagePrefix, routeID, day)
}

// usageKeyForDay is prefix || sha256(route ID) || big-endian UTC day.
func usageKeyForDay(prefix []byte, routeID string, day uint64) []byte {
	routeHash := sha256.Sum256([]byte(routeID))
	key := make([]byte, len(prefix)+len(routeHash)+8)
	copy(key, prefix)
	copy(key[len(prefix):], routeHash[:])
	binary.BigEndian.PutUint64(key[len(prefix)+len(routeHash):], day)
	return key
}
