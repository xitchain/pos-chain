package evmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	validatoradmissiontypes "github.com/xitcoin-xtc/pos-chain/x/validatoradmission/types"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// admissionGenesis returns a genesis with the given approvals and one gentx
// creating the validator spelled gentxOperator.
func admissionGenesis(t *testing.T, app *EVMD, approved []string, gentxOperator string) GenesisState {
	t.Helper()
	admission, err := json.Marshal(validatoradmissiontypes.GenesisState{
		Authority:          sdk.AccAddress(bytes.Repeat([]byte{1}, 20)).String(),
		ApprovedValidators: approved,
	})
	require.NoError(t, err)

	builder := app.txConfig.NewTxBuilder()
	require.NoError(t, builder.SetMsgs(&stakingtypes.MsgCreateValidator{
		Description:       stakingtypes.Description{Moniker: "validator"},
		Commission:        stakingtypes.CommissionRates{Rate: sdkmath.LegacyZeroDec(), MaxRate: sdkmath.LegacyZeroDec(), MaxChangeRate: sdkmath.LegacyZeroDec()},
		MinSelfDelegation: sdkmath.OneInt(),
		ValidatorAddress:  gentxOperator,
		Value:             sdk.NewInt64Coin("axtc", 1),
	}))
	gentx, err := app.txConfig.TxJSONEncoder()(builder.GetTx())
	require.NoError(t, err)
	genutil, err := app.appCodec.MarshalJSON(&genutiltypes.GenesisState{GenTxs: []json.RawMessage{gentx}})
	require.NoError(t, err)

	return GenesisState{
		validatoradmissiontypes.ModuleName: admission,
		genutiltypes.ModuleName:            genutil,
	}
}

// A genesis must name every approved operator, in the approval list and in
// the gentxs, under its canonical (lower-case bech32) spelling. The bech32
// decoder also accepts the upper-case spelling of an address, so comparing
// spellings exactly would let one operator be listed twice.
func TestValidatorAdmissionGenesisRequiresCanonicalOperators(t *testing.T) {
	app, _ := setup(false, 0, "xitcoin-admission-genesis-test", 101089)
	validator := sdk.ValAddress(bytes.Repeat([]byte{2}, 20)).String()
	upper := strings.ToUpper(validator)

	require.NoError(t, app.validateValidatorAdmissionGenesis(admissionGenesis(t, app, []string{validator}, validator)))

	for name, tc := range map[string]struct {
		approved []string
		gentx    string
		reason   string
	}{
		"operator approved twice under two spellings": {[]string{validator, upper}, validator, "not canonical"},
		"operator approved in upper case":             {[]string{upper}, upper, "not canonical"},
		"gentx in upper case":                         {[]string{validator}, upper, "not canonical"},
		"gentx operator not approved": {
			[]string{validator}, sdk.ValAddress(bytes.Repeat([]byte{3}, 20)).String(), "not approved",
		},
	} {
		err := app.validateValidatorAdmissionGenesis(admissionGenesis(t, app, tc.approved, tc.gentx))
		require.ErrorContains(t, err, tc.reason, name)
	}
}
