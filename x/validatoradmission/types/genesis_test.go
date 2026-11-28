package types

import (
	"bytes"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func TestGenesisStateValidate(t *testing.T) {
	authority := sdk.AccAddress(bytes.Repeat([]byte{1}, 20)).String()
	validator := sdk.ValAddress(bytes.Repeat([]byte{2}, 20)).String()

	valid := GenesisState{
		Authority:          authority,
		ApprovedValidators: []string{validator},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid state rejected: %v", err)
	}

	cases := []GenesisState{
		{ApprovedValidators: []string{validator}},
		{Authority: authority},
		{Authority: "invalid-address", ApprovedValidators: []string{validator}},
		{Authority: authority, ApprovedValidators: []string{"invalid-validator"}},
		{Authority: authority, ApprovedValidators: []string{validator, validator}},
	}

	for _, state := range cases {
		if err := state.Validate(); err == nil {
			t.Fatalf("invalid state accepted: %#v", state)
		}
	}
}

func TestGenesisStateAllowsLocalTestDenomination(t *testing.T) {
	authority := sdk.AccAddress(bytes.Repeat([]byte{3}, 20)).String()
	validator := sdk.ValAddress(bytes.Repeat([]byte{4}, 20)).String()
	state := GenesisState{
		Authority:             authority,
		ApprovedValidators:    []string{validator},
		MaxApprovedValidators: 1,
		MinimumSelfDelegation: "1000000000000000000atest",
	}
	if err := state.Validate(); err != nil {
		t.Fatalf("local genesis denomination rejected: %v", err)
	}
	if err := ValidatePolicy(state.MaxApprovedValidators, state.MinimumSelfDelegation); err == nil {
		t.Fatal("runtime policy must remain restricted to axtc")
	}
}

// The bech32 decoder accepts the upper-case spelling of an address and
// approvals are stored under the canonical (lower-case) spelling, so a
// genesis must spell every approved operator canonically: otherwise one
// operator could be listed twice, passing the duplicate check, counting twice
// against max_approved_validators and storing a single approval.
func TestGenesisStateRejectsNonCanonicalApprovals(t *testing.T) {
	authority := sdk.AccAddress(bytes.Repeat([]byte{1}, 20)).String()
	validator := sdk.ValAddress(bytes.Repeat([]byte{2}, 20)).String()
	other := sdk.ValAddress(bytes.Repeat([]byte{5}, 20)).String()
	upper := strings.ToUpper(validator)

	// The upper-case spelling decodes to the same operator.
	decoded, err := sdk.ValAddressFromBech32(upper)
	if err != nil || decoded.String() != validator {
		t.Fatalf("upper-case spelling %s does not decode to %s: %v", upper, validator, err)
	}

	for name, approved := range map[string][]string{
		"upper case alone":         {upper},
		"both spellings":           {validator, upper},
		"both spellings, reversed": {upper, validator},
		"among other operators":    {other, upper},
	} {
		state := GenesisState{Authority: authority, ApprovedValidators: approved}
		err := state.Validate()
		if err == nil || !strings.Contains(err.Error(), "not canonical") {
			t.Fatalf("%s: non-canonical approval accepted or rejected for another reason: %v", name, err)
		}
	}

	state := GenesisState{Authority: authority, ApprovedValidators: []string{validator, other}}
	if err := state.Validate(); err != nil {
		t.Fatalf("canonical approvals rejected: %v", err)
	}
}

func TestValidateCanonicalOperator(t *testing.T) {
	validator := sdk.ValAddress(bytes.Repeat([]byte{2}, 20)).String()
	if err := ValidateCanonicalOperator(validator); err != nil {
		t.Fatalf("canonical operator rejected: %v", err)
	}
	for _, address := range []string{
		strings.ToUpper(validator),
		"",
		"invalid-validator",
		sdk.AccAddress(bytes.Repeat([]byte{2}, 20)).String(),
	} {
		if err := ValidateCanonicalOperator(address); err == nil {
			t.Fatalf("%q accepted", address)
		}
	}
}
