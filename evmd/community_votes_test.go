package evmd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/xitcoin-xtc/pos-chain/evmd/config"
	validatorincentivestypes "github.com/xitcoin-xtc/pos-chain/x/validatorincentives/types"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/cosmos-sdk/x/gov"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
)

type voteFixture struct {
	app      *EVMD
	ctx      sdk.Context
	server   govv1.MsgServer
	denom    string
	proposer sdk.AccAddress
	staker   sdk.AccAddress
}

// newVoteFixture runs the upgrade handler, then funds a proposer and a staker
// who holds most of the stake.
func newVoteFixture(t *testing.T) voteFixture {
	t.Helper()
	app, ctx, validator, denom := penaltyTestApp(t)
	_, err := app.communityVotesHandler(ctx, upgradetypes.Plan{}, app.ModuleManager.GetVersionMap())
	require.NoError(t, err)
	f := voteFixture{
		app: app, ctx: ctx, server: govkeeper.NewMsgServerImpl(&app.GovKeeper), denom: denom,
		proposer: sdk.AccAddress("community-proposer--"), staker: sdk.AccAddress("community-staker----"),
	}
	fund(t, app, ctx, f.proposer, denom, f.xtc(2_000).Amount)
	stake := f.xtc(1_000_000).Amount
	fund(t, app, ctx, f.staker, denom, stake)
	_, err = app.StakingKeeper.Delegate(ctx, f.staker, stake, 1, validator, true)
	require.NoError(t, err)
	return f
}

func (f voteFixture) xtc(amount int64) sdk.Coin {
	return sdk.NewCoin(f.denom, sdkmath.NewInt(amount).Mul(sdkmath.NewIntWithDecimal(1, 18)))
}

func (f voteFixture) propose(deposit int64, messages ...sdk.Msg) (uint64, error) {
	msg, err := govv1.NewMsgSubmitProposal(messages, sdk.NewCoins(f.xtc(deposit)), f.proposer.String(),
		"community vote", "Title", "Summary", false)
	if err != nil {
		return 0, err
	}
	// A failed transaction leaves no trace.
	ctx, write := f.ctx.CacheContext()
	res, err := f.server.SubmitProposal(ctx, msg)
	if err != nil {
		return 0, err
	}
	write()
	return res.ProposalId, nil
}

func (f voteFixture) balance(address sdk.AccAddress) string {
	return f.app.BankKeeper.GetBalance(f.ctx, address, f.denom).Amount.String()
}

func (f voteFixture) close(t *testing.T, id uint64) govv1.Proposal {
	t.Helper()
	ctx := f.ctx.WithBlockTime(f.ctx.BlockTime().Add(7*24*time.Hour + time.Second))
	require.NoError(t, gov.EndBlocker(ctx, &f.app.GovKeeper))
	proposal, err := f.app.GovKeeper.Proposals.Get(ctx, id)
	require.NoError(t, err)
	return proposal
}

func TestCommunityVoteTerms(t *testing.T) {
	for chainID, expected := range map[string]communityVoteTerms{
		config.MainnetCosmosChainID:   {1_000, 5_000, 7 * 24 * time.Hour, 3 * 24 * time.Hour},
		config.PQTestnetCosmosChainID: {5, 25, 2 * 24 * time.Hour, 24 * time.Hour},
	} {
		params := CommunityVoteParams(govv1.DefaultParams(), chainID, "axtc")
		require.NoError(t, params.ValidateBasic(), chainID)
		require.Equal(t, expected, communityVoteTermsFor(chainID))
		require.Equal(t, sdkmath.NewInt(expected.deposit).Mul(sdkmath.NewIntWithDecimal(1, 18)).String(),
			sdk.Coins(params.MinDeposit).AmountOf("axtc").String())
	}
}

func TestCommunityVotePassesAndExecutesNothing(t *testing.T) {
	f := newVoteFixture(t)
	supply := f.app.BankKeeper.GetSupply(f.ctx, f.denom).Amount.String()
	funds := f.balance(f.proposer)

	_, err := f.propose(999)
	require.Error(t, err, "the whole deposit is paid with the proposal")
	require.Equal(t, funds, f.balance(f.proposer))

	id, err := f.propose(1_000)
	require.NoError(t, err)
	proposal, err := f.app.GovKeeper.Proposals.Get(f.ctx, id)
	require.NoError(t, err)
	require.Equal(t, govv1.StatusVotingPeriod, proposal.Status)

	_, err = f.server.Vote(f.ctx, govv1.NewMsgVote(f.staker, id, govv1.OptionYes, ""))
	require.NoError(t, err)
	require.Equal(t, govv1.StatusPassed, f.close(t, id).Status)
	require.Equal(t, funds, f.balance(f.proposer), "the deposit is returned")
	require.Equal(t, supply, f.app.BankKeeper.GetSupply(f.ctx, f.denom).Amount.String())
}

// x/gov itself refuses a message, whatever the path to its message server.
func TestProposalsThatExecuteMessagesStayRefused(t *testing.T) {
	f := newVoteFixture(t)
	authority := authtypes.NewModuleAddress(govtypes.ModuleName)
	for name, msg := range map[string]sdk.Msg{
		"payment": banktypes.NewMsgSend(authority, f.proposer, sdk.NewCoins(f.xtc(1))),
		"upgrade": &upgradetypes.MsgSoftwareUpgrade{Authority: authority.String(), Plan: upgradetypes.Plan{Name: "x", Height: 1_000_000}},
	} {
		_, err := f.propose(1_000, msg)
		require.ErrorContains(t, err, "proposals that execute messages are disabled", name)
	}
}

func TestForfeitedDepositsFundTheIncentiveTreasury(t *testing.T) {
	treasury := authtypes.NewModuleAddress(validatorincentivestypes.TreasuryAccountName)

	f := newVoteFixture(t)
	supply := f.app.BankKeeper.GetSupply(f.ctx, f.denom).Amount.String()
	id, err := f.propose(1_000)
	require.NoError(t, err)
	_, err = f.server.Vote(f.ctx, govv1.NewMsgVote(f.staker, id, govv1.OptionNoWithVeto, ""))
	require.NoError(t, err)
	require.Equal(t, govv1.StatusRejected, f.close(t, id).Status)
	require.Equal(t, f.xtc(1_000).Amount.String(), f.balance(treasury))
	require.Equal(t, supply, f.app.BankKeeper.GetSupply(f.ctx, f.denom).Amount.String(), "nothing is destroyed")

	f = newVoteFixture(t)
	supply = f.app.BankKeeper.GetSupply(f.ctx, f.denom).Amount.String()
	id, err = f.propose(1_000)
	require.NoError(t, err)
	_, err = f.server.CancelProposal(f.ctx, govv1.NewMsgCancelProposal(id, f.proposer.String()))
	require.NoError(t, err)
	require.Equal(t, f.xtc(500).Amount.String(), f.balance(treasury), "half of the deposit")
	require.Equal(t, f.xtc(1_500).Amount.String(), f.balance(f.proposer))
	require.Equal(t, supply, f.app.BankKeeper.GetSupply(f.ctx, f.denom).Amount.String(), "nothing is destroyed")
}
