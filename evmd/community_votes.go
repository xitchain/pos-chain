package evmd

import (
	"context"
	"time"

	"github.com/xitcoin-xtc/pos-chain/evmd/config"
	validatorincentivestypes "github.com/xitcoin-xtc/pos-chain/x/validatorincentives/types"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
)

// CommunityVotesUpgradeName is the coordinated binary upgrade that opens
// community votes (docs/community-votes.md): anyone can submit a proposal that
// carries no message, and staked XTC votes on it. Nothing is executed when it
// passes. Proposals that carry a message are still refused. The upgrade also
// sets the deposits and periods of CommunityVoteParams. It adds or removes no
// store.
const CommunityVotesUpgradeName = "xitcoin-community-votes-v1"

// communityVoteTerms are the deposits, in whole XTC, and periods of a vote.
type communityVoteTerms struct {
	deposit, expeditedDeposit           int64
	votingPeriod, expeditedVotingPeriod time.Duration
}

func communityVoteTermsFor(chainID string) communityVoteTerms {
	if chainID == config.PQTestnetCosmosChainID {
		// The faucet gives 10 XTC: one request is enough to propose.
		return communityVoteTerms{5, 25, 2 * 24 * time.Hour, 24 * time.Hour}
	}
	return communityVoteTerms{1_000, 5_000, 7 * 24 * time.Hour, 3 * 24 * time.Hour}
}

// CommunityVoteParams returns params with the terms of community votes. The
// whole deposit is paid with the proposal, so that it goes to a vote at once.
func CommunityVoteParams(params govv1.Params, chainID, denom string) govv1.Params {
	terms := communityVoteTermsFor(chainID)
	xtc := func(amount int64) sdk.Coins {
		return sdk.NewCoins(sdk.NewCoin(denom, sdkmath.NewInt(amount).Mul(sdkmath.NewIntWithDecimal(1, 18))))
	}
	params.MinDeposit = xtc(terms.deposit)
	params.ExpeditedMinDeposit = xtc(terms.expeditedDeposit)
	params.VotingPeriod = &terms.votingPeriod
	params.ExpeditedVotingPeriod = &terms.expeditedVotingPeriod
	params.MinInitialDepositRatio = sdkmath.LegacyOneDec().String()
	return params
}

func (app EVMD) communityVotesHandler(ctx context.Context, _ upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
	versions, err := app.ModuleManager.RunMigrations(ctx, app.Configurator(), fromVM)
	if err != nil {
		return nil, err
	}
	denom, err := app.StakingKeeper.BondDenom(ctx)
	if err != nil {
		return nil, err
	}
	params, err := app.GovKeeper.Params.Get(ctx)
	if err != nil {
		return nil, err
	}
	params = CommunityVoteParams(params, sdk.UnwrapSDKContext(ctx).ChainID(), denom)
	// The gov message server validates the parameters before it stores them.
	if _, err := govkeeper.NewMsgServerImpl(&app.GovKeeper).UpdateParams(ctx, &govv1.MsgUpdateParams{
		Authority: app.GovKeeper.GetAuthority(), Params: params,
	}); err != nil {
		return nil, err
	}
	return versions, nil
}

// governanceBankKeeper is the bank keeper given to x/gov. The standard module
// destroys the deposit of a vetoed proposal and the fee of a cancelled one; on
// Xitchain they go to the validator incentive treasury and the supply does not
// change.
type governanceBankKeeper struct {
	bankkeeper.Keeper
}

var _ govtypes.BankKeeper = governanceBankKeeper{}

// BurnCoins moves the coins x/gov wants to destroy to the treasury.
func (k governanceBankKeeper) BurnCoins(ctx context.Context, moduleName string, amount sdk.Coins) error {
	return k.SendCoinsFromModuleToModule(ctx, moduleName, validatorincentivestypes.TreasuryAccountName, amount)
}
