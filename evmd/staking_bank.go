package evmd

import (
	"context"

	validatorincentivestypes "github.com/xitcoin-xtc/pos-chain/x/validatorincentives/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// stakingBankKeeper is the bank keeper given to x/staking. The standard module
// destroys slashed stake and consensus key rotation fees; on Xitchain they go to
// the validator incentive treasury and the supply does not change.
//
// Only x/staking receives it. The bridge, the EVM and every other module keep
// the ordinary bank keeper and their own burns.
type stakingBankKeeper struct {
	stakingtypes.BankKeeper
}

var _ stakingtypes.BankKeeper = stakingBankKeeper{}

// BurnCoins moves the coins x/staking wants to destroy to the treasury.
func (k stakingBankKeeper) BurnCoins(ctx context.Context, moduleName string, amount sdk.Coins) error {
	return k.SendCoinsFromModuleToModule(ctx, moduleName, validatorincentivestypes.TreasuryAccountName, amount)
}
