package evmd

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"

	testconstants "github.com/xitcoin-xtc/pos-chain/testutil/constants"
	validatorincentivestypes "github.com/xitcoin-xtc/pos-chain/x/validatorincentives/types"
	evmtypes "github.com/xitcoin-xtc/pos-chain/x/vm/types"

	coreheader "cosmossdk.io/core/header"
	sdkmath "cosmossdk.io/math"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// stakingBalances are the amounts a penalty may move.
type stakingBalances struct{ supply, treasury, bonded, notBonded, rotation sdkmath.Int }

func readStakingBalances(app *EVMD, ctx sdk.Context, denom string) stakingBalances {
	of := func(module string) sdkmath.Int {
		return app.BankKeeper.GetBalance(ctx, authtypes.NewModuleAddress(module), denom).Amount
	}
	return stakingBalances{
		supply:    app.BankKeeper.GetSupply(ctx, denom).Amount,
		treasury:  of(validatorincentivestypes.TreasuryAccountName),
		bonded:    of(stakingtypes.BondedPoolName),
		notBonded: of(stakingtypes.NotBondedPoolName),
		rotation:  of(stakingtypes.KeyRotationFeePoolName),
	}
}

func penaltyTestApp(t *testing.T) (*EVMD, sdk.Context, stakingtypes.Validator, string) {
	t.Helper()
	evmtypes.NewEVMConfigurator().ResetTestConfig()
	chainID := testconstants.ExampleChainID
	app := Setup(t, chainID.ChainID, chainID.EVMChainID)
	height, now := app.LastBlockHeight()+1, time.Unix(1800000000, 0).UTC()
	ctx := app.NewContextLegacy(false, cmtproto.Header{Height: height, ChainID: chainID.ChainID, Time: now}).
		WithHeaderInfo(coreheader.Info{Height: height, ChainID: chainID.ChainID, Time: now})
	denom, err := app.StakingKeeper.BondDenom(ctx)
	require.NoError(t, err)
	validators, err := app.StakingKeeper.GetBondedValidatorsByPower(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, validators)
	return app, ctx, validators[0], denom
}

func fund(t *testing.T, app *EVMD, ctx sdk.Context, to sdk.AccAddress, denom string, amount sdkmath.Int) {
	t.Helper()
	coins := sdk.NewCoins(sdk.NewCoin(denom, amount))
	require.NoError(t, app.BankKeeper.MintCoins(ctx, minttypes.ModuleName, coins))
	require.NoError(t, app.BankKeeper.SendCoinsFromModuleToAccount(ctx, minttypes.ModuleName, to, coins))
}

// A slash takes from the bonded stake and from the stake already unbonding;
// both parts reach the treasury to the last unit and nothing is destroyed.
func TestSlashedStakeFundsTheIncentiveTreasury(t *testing.T) {
	app, ctx, validator, denom := penaltyTestApp(t)
	operator, err := sdk.ValAddressFromBech32(validator.OperatorAddress)
	require.NoError(t, err)
	delegator := sdk.AccAddress([]byte("penalty-delegator---"))
	stake := sdk.TokensFromConsensusPower(1000, sdk.DefaultPowerReduction)
	fund(t, app, ctx, delegator, denom, stake)
	shares, err := app.StakingKeeper.Delegate(ctx, delegator, stake, stakingtypes.Unbonded, validator, true)
	require.NoError(t, err)

	infraction := ctx.BlockHeight()
	power := func() int64 {
		v, err := app.StakingKeeper.GetValidator(ctx, operator)
		require.NoError(t, err)
		return v.GetConsensusPower(sdk.DefaultPowerReduction)
	}()
	ctx = ctx.WithBlockHeight(infraction + 5)
	_, unbonded, err := app.StakingKeeper.Undelegate(ctx, delegator, operator, shares.QuoInt64(2))
	require.NoError(t, err)
	require.True(t, unbonded.IsPositive())

	before := readStakingBalances(app, ctx, denom)
	consensus, err := validator.GetConsAddr()
	require.NoError(t, err)
	slashed, err := app.StakingKeeper.Slash(ctx, consensus, infraction, power, sdkmath.LegacyNewDecWithPrec(5, 2))
	require.NoError(t, err)
	require.True(t, slashed.IsPositive())
	after := readStakingBalances(app, ctx, denom)

	require.Equal(t, before.supply.String(), after.supply.String(), "nothing is destroyed")
	fromBonded, fromUnbonding := before.bonded.Sub(after.bonded), before.notBonded.Sub(after.notBonded)
	require.True(t, fromBonded.IsPositive())
	require.True(t, fromUnbonding.IsPositive())
	require.Equal(t, fromBonded.Add(fromUnbonding).String(), after.treasury.Sub(before.treasury).String())
}

func TestKeyRotationFeeFundsTheIncentiveTreasury(t *testing.T) {
	app, ctx, validator, denom := penaltyTestApp(t)
	operator, err := sdk.ValAddressFromBech32(validator.OperatorAddress)
	require.NoError(t, err)
	fee, err := app.StakingKeeper.KeyRotationFee(ctx)
	require.NoError(t, err)
	require.True(t, fee.IsPositive())
	fund(t, app, ctx, sdk.AccAddress(operator), denom, fee.Amount)

	key, err := codectypes.NewAnyWithValue(ed25519.GenPrivKeyFromSecret([]byte("new consensus key")).PubKey())
	require.NoError(t, err)
	before := readStakingBalances(app, ctx, denom)
	_, err = stakingkeeper.NewMsgServerImpl(app.StakingKeeper).RotateConsPubKey(ctx, &stakingtypes.MsgRotateConsPubKey{
		ValidatorAddress: validator.OperatorAddress, NewPubkey: key,
	})
	require.NoError(t, err)
	after := readStakingBalances(app, ctx, denom)

	require.Equal(t, before.supply.String(), after.supply.String(), "nothing is destroyed")
	require.Equal(t, fee.Amount.String(), after.treasury.Sub(before.treasury).String())
	require.True(t, after.rotation.IsZero())
}

// The change is limited to x/staking: the bridge and the EVM still burn.
func TestOtherModulesStillBurn(t *testing.T) {
	app, ctx, _, denom := penaltyTestApp(t)
	coins := sdk.NewCoins(sdk.NewInt64Coin(denom, 1000))
	require.NoError(t, app.BankKeeper.MintCoins(ctx, "bridge", coins))
	before := readStakingBalances(app, ctx, denom)
	require.NoError(t, app.BankKeeper.BurnCoins(ctx, "bridge", coins))
	after := readStakingBalances(app, ctx, denom)
	require.Equal(t, "1000", before.supply.Sub(after.supply).String())
	require.Equal(t, before.treasury.String(), after.treasury.String())
}
