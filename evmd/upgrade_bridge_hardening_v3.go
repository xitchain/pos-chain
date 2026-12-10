package evmd

import (
	"context"

	"github.com/cosmos/cosmos-sdk/types/module"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
)

// BridgeHardeningV3UpgradeName is the coordinated binary upgrade that
// changes which x/bridge transactions are valid:
//
//   - inbound mints and outbound burns have separate daily buckets, each
//     limited by the route's daily_limit (x/bridge consensus version 1 to 2,
//     see bridgekeeper.Keeper.MigrateSplitDailyUsage);
//   - a guardian pause must expire within 24 hours of the block time, a pause
//     of a route that is already paused succeeds and consumes its ID, and a
//     pause reads only the route ID and guardian of the stored configuration.
//
// It adds or removes no store.
const BridgeHardeningV3UpgradeName = "xitcoin-bridge-hardening-v3"

func (app EVMD) bridgeHardeningV3Handler(ctx context.Context, _ upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
	return app.ModuleManager.RunMigrations(ctx, app.Configurator(), fromVM)
}
