package validatoradmission

import (
	"bytes"
	"testing"

	protov2 "google.golang.org/protobuf/proto"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdktestutil "github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	govv1beta1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1beta1"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/xitcoin-xtc/pos-chain/x/validatoradmission/keeper"
	"github.com/xitcoin-xtc/pos-chain/x/validatoradmission/types"
)

type testTx struct {
	messages []sdk.Msg
}

func (tx testTx) GetMsgs() []sdk.Msg {
	return tx.messages
}

func (tx testTx) GetMsgsV2() ([]protov2.Message, error) {
	return nil, nil
}

func TestAdmissionAnteHandlerBlocksAndAllowsValidatorActions(t *testing.T) {
	key := storetypes.NewKVStoreKey(types.StoreKey)
	ctx := sdktestutil.DefaultContext(
		key,
		storetypes.NewTransientStoreKey("validator_admission_ante_test"),
	)

	validatorAddress := sdk.ValAddress(bytes.Repeat([]byte{21}, 20)).String()
	admissionKeeper := keeper.NewKeeper(key)

	minimumSelfDelegation, err := sdk.ParseCoinNormalized(
		types.DefaultMinimumSelfDelegation,
	)
	if err != nil {
		t.Fatalf("minimum self delegation parsing failed: %v", err)
	}

	actions := []struct {
		name string
		tx   sdk.Tx
	}{
		{
			name: "create validator",
			tx: testTx{messages: []sdk.Msg{
				&stakingtypes.MsgCreateValidator{
					ValidatorAddress: validatorAddress,
					Value:            minimumSelfDelegation,
				},
			}},
		},
		{
			name: "unjail validator",
			tx: testTx{messages: []sdk.Msg{
				&slashingtypes.MsgUnjail{ValidatorAddr: validatorAddress},
			}},
		},
	}

	for _, action := range actions {
		t.Run(action.name, func(t *testing.T) {
			nextCalled := false
			handler := NewAdmissionAnteHandler(
				admissionKeeper,
				func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
					nextCalled = true
					return ctx, nil
				},
			)

			if _, err := handler(ctx, action.tx, false); err == nil {
				t.Fatal("unapproved validator action was accepted")
			}
			if nextCalled {
				t.Fatal("unapproved validator action reached normal handler")
			}

			admissionKeeper.SetApprovedValidator(ctx, validatorAddress, true)
			nextCalled = false

			if _, err := handler(ctx, action.tx, false); err != nil {
				t.Fatalf("approved validator action was rejected: %v", err)
			}
			if !nextCalled {
				t.Fatal("approved validator action did not reach normal handler")
			}

			admissionKeeper.SetApprovedValidator(ctx, validatorAddress, false)
		})
	}
}

// A proposal without message is a vote that executes nothing: it passes. A
// proposal that carries any message, a legacy proposal and a proposal wrapped
// in MsgExec are refused.
func TestAdmissionAnteHandlerOnlyAcceptsProposalsWithoutMessage(t *testing.T) {
	f := newAdmissionFixture(t)
	proposal := func(msgs ...sdk.Msg) *govtypes.MsgSubmitProposal {
		msg, err := govtypes.NewMsgSubmitProposal(msgs, nil, f.operator.String(), "metadata", "t", "s", false)
		if err != nil {
			t.Fatalf("proposal construction failed: %v", err)
		}
		return msg
	}
	delegate := &stakingtypes.MsgDelegate{DelegatorAddress: f.operator.String()}
	for name, test := range map[string]struct {
		msg      sdk.Msg
		accepted bool
	}{
		"vote without message": {proposal(), true},
		"message":              {proposal(delegate), false},
		"several messages":     {proposal(delegate, delegate), false},
		"wrapped in MsgExec":   {exec(f.operator, proposal()), false},
		"legacy proposal":      {&govv1beta1.MsgSubmitProposal{Proposer: f.operator.String()}, false},
	} {
		t.Run(name, func(t *testing.T) {
			nextCalled := false
			handler := NewAdmissionAnteHandler(f.keeper, func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
				nextCalled = true
				return ctx, nil
			})
			_, err := handler(f.ctx, testTx{messages: []sdk.Msg{test.msg}}, false)
			if (err == nil) != test.accepted || nextCalled != test.accepted {
				t.Fatalf("accepted = %v, want %v (%v)", nextCalled, test.accepted, err)
			}
		})
	}
}
