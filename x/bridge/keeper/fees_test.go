package keeper

import (
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

const feeTestDestination = "0x00000000000000000000000000000000000000C5"

func (h *bridgeHarness) updateFees(t *testing.T, bps uint32, minimum string) {
	t.Helper()
	collector := h.collector.String()
	if bps == 0 && minimum == "0" {
		collector = ""
	}
	if _, err := h.server.UpdateFeeParams(h.ctx, &types.MsgUpdateFeeParams{
		Authority: h.authority, FeeBps: bps, MinOutboundFee: minimum, FeeCollector: collector,
	}); err != nil {
		t.Fatal(err)
	}
}

// mint settles an inbound attestation of amount to the first user and
// returns the bridge_inbound_settled event attributes.
func (h *bridgeHarness) mint(t *testing.T, deposit byte, amount string) map[string]string {
	t.Helper()
	msg := h.attestationMsg(deposit, amount, h.users[0])
	h.signAttestation(&msg, testChainID, h.signers[0], h.signers[1])
	ctx := h.ctx.WithEventManager(sdk.NewEventManager())
	if _, err := h.server.SubmitAttestation(ctx, &msg); err != nil {
		t.Fatal(err)
	}
	return lastEvent(t, ctx, "bridge_inbound_settled")
}

func (h *bridgeHarness) burn(amount string) (*types.MsgInitiateOutboundTransferResponse, sdk.Context, error) {
	ctx := h.ctx.WithEventManager(sdk.NewEventManager())
	response, err := h.server.InitiateOutboundTransfer(ctx, &types.MsgInitiateOutboundTransfer{
		Sender: h.users[0].String(), RouteId: "cronos-testnet-xitcoin-testnet", Destination: feeTestDestination, Amount: amount,
	})
	return response, ctx, err
}

func lastEvent(t *testing.T, ctx sdk.Context, kind string) map[string]string {
	t.Helper()
	events := ctx.EventManager().Events()
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == kind {
			attributes := map[string]string{}
			for _, attribute := range events[i].Attributes {
				attributes[attribute.Key] = attribute.Value
			}
			return attributes
		}
	}
	t.Fatalf("no %s event", kind)
	return nil
}

func TestInboundCommissionSplitsTheMint(t *testing.T) {
	h := newBridgeHarness(t)
	h.updateFees(t, 100, "3") // 1 %; the minimum applies only outbound
	received, supply := h.balance(h.users[0]), h.supply()

	event := h.mint(t, 0, "250")

	// floor(250 * 100 / 10000) = 2, rounded down in favour of the recipient.
	if got := new(big.Int).Sub(h.balance(h.users[0]), received); got.Int64() != 248 {
		t.Fatalf("recipient received %s, want 248", got)
	}
	if got := h.balance(h.collector); got.Int64() != 2 {
		t.Fatalf("collector received %s, want 2", got)
	}
	// The whole attested amount is minted and counted: it is what the
	// Cronos vault locked.
	if got := new(big.Int).Sub(h.supply(), supply); got.Int64() != 250 {
		t.Fatalf("supply grew by %s, want 250", got)
	}
	if h.keeper.OutstandingAmount(h.ctx).Int64() != 250 || h.keeper.DailyUsage(h.ctx, h.config().RouteID).Int64() != 250 {
		t.Fatalf("outstanding %s / daily usage %s, want 250", h.keeper.OutstandingAmount(h.ctx), h.keeper.DailyUsage(h.ctx, h.config().RouteID))
	}
	if event["amount"] != "250" || event["fee"] != "2" || event["recipient_amount"] != "248" {
		t.Fatalf("inbound event %v", event)
	}
	if h.balance(authtypes.NewModuleAddress(types.ModuleName)).Sign() != 0 {
		t.Fatal("the bridge module kept XTC")
	}
}

func TestOutboundCommissionBurnsTheNetAmount(t *testing.T) {
	h := newBridgeHarness(t)
	h.mint(t, 0, "300")
	h.updateFees(t, 100, "3")
	balance, supply, outstanding := h.balance(h.users[0]), h.supply(), h.keeper.OutstandingAmount(h.ctx).Int64()

	// fee = max(3, floor(250 * 1 %) = 2) = 3, net = 247.
	response, ctx, err := h.burn("250")
	if err != nil {
		t.Fatal(err)
	}
	if spent := new(big.Int).Sub(balance, h.balance(h.users[0])); spent.Int64() != 250 {
		t.Fatalf("sender paid %s, want the gross 250", spent)
	}
	if got := h.balance(h.collector); got.Int64() != 3 {
		t.Fatalf("collector received %s, want 3", got)
	}
	if burned := new(big.Int).Sub(supply, h.supply()); burned.Int64() != 247 {
		t.Fatalf("burned %s, want the net 247", burned)
	}
	if got := h.keeper.OutstandingAmount(h.ctx).Int64(); got != outstanding-247 {
		t.Fatalf("outstanding %d, want %d", got, outstanding-247)
	}
	if got := h.keeper.OutboundDailyUsage(h.ctx, h.config().RouteID).Int64(); got != 247 {
		t.Fatalf("outbound daily usage %d, want the net 247", got)
	}
	event := lastEvent(t, ctx, "bridge_outbound_burned")
	if event["amount"] != "247" || event["gross_amount"] != "250" || event["fee"] != "3" {
		t.Fatalf("outbound event %v", event)
	}
	// The request ID, hence the Cronos sourceBurnId and refundBurnId, binds
	// the net amount the vault releases.
	id, _, err := types.ParseRequestID(response.RequestId)
	if err != nil {
		t.Fatal(err)
	}
	want := types.OutboundRequestID(h.config().RouteID, h.users[0].String(), common.HexToAddress(feeTestDestination), sdkmath.NewInt(247), response.Nonce)
	if id != want {
		t.Fatal("the request ID does not bind the net amount")
	}
	record, found, err := h.keeper.GetOutboundTransfer(h.ctx, id)
	if err != nil || !found || record.Amount != "247" || record.GrossAmount != "250" || record.FeeAmount != "3" || record.Validate() != nil {
		t.Fatalf("record %+v (found %v, err %v)", record, found, err)
	}
}

func TestOutboundAmountNotAboveTheCommissionIsRefused(t *testing.T) {
	h := newBridgeHarness(t)
	h.mint(t, 0, "300")
	h.updateFees(t, 10, "3")
	before := h.snapshot()
	balance, collector, nonce := h.balance(h.users[0]), h.balance(h.collector), h.keeper.OutboundNonce(h.ctx)
	for _, amount := range []string{"1", "3"} {
		_, _, err := h.burn(amount)
		if !errors.Is(err, types.ErrAmountBelowFee) || !strings.Contains(err.Error(), "minimum outbound amount is 4") {
			t.Fatalf("burn of %s: %v", amount, err)
		}
	}
	h.requireUnchanged("refused burn", before)
	if h.balance(h.users[0]).Cmp(balance) != 0 || h.balance(h.collector).Cmp(collector) != 0 || h.keeper.OutboundNonce(h.ctx) != nonce {
		t.Fatal("a refused burn changed balances or the nonce")
	}
	// One above the minimum fee is accepted and releases 1.
	if _, ctx, err := h.burn("4"); err != nil || lastEvent(t, ctx, "bridge_outbound_burned")["amount"] != "1" {
		t.Fatalf("burn of 4: %v", err)
	}
}

func TestZeroCommissionKeepsTransfersUnchanged(t *testing.T) {
	h := newBridgeHarness(t)
	// Never set, then explicitly zero: both charge nothing.
	for round, set := range []bool{false, true} {
		if set {
			h.updateFees(t, 0, "0")
		}
		received := h.balance(h.users[0])
		event := h.mint(t, byte(round), "120")
		if got := new(big.Int).Sub(h.balance(h.users[0]), received); got.Int64() != 120 || event["fee"] != "0" || event["recipient_amount"] != "120" {
			t.Fatalf("round %d: inbound received %s, event %v", round, got, event)
		}
		balance, supply := h.balance(h.users[0]), h.supply()
		_, ctx, err := h.burn("120")
		if err != nil {
			t.Fatal(err)
		}
		event = lastEvent(t, ctx, "bridge_outbound_burned")
		if new(big.Int).Sub(balance, h.balance(h.users[0])).Int64() != 120 || new(big.Int).Sub(supply, h.supply()).Int64() != 120 ||
			event["amount"] != "120" || event["gross_amount"] != "120" || event["fee"] != "0" {
			t.Fatalf("round %d: outbound event %v", round, event)
		}
		if h.balance(h.collector).Sign() != 0 {
			t.Fatal("a zero commission paid the collector")
		}
	}
}

func TestCommissionIsFixedWhenTheTransferIsProcessed(t *testing.T) {
	h := newBridgeHarness(t)
	h.mint(t, 0, "300")
	h.updateFees(t, 100, "3")
	response, _, err := h.burn("200")
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := types.ParseRequestID(response.RequestId)
	if err != nil {
		t.Fatal(err)
	}
	before, _, _ := h.keeper.GetOutboundTransfer(h.ctx, id)

	// A later change, even to zero or to the caps, leaves the in-flight
	// transfer, its request ID and the net amount to release unchanged.
	h.updateFees(t, 0, "0")
	h.updateFees(t, types.MaxFeeBps, types.MaxMinOutboundFee().String())
	after, found, err := h.keeper.GetOutboundTransfer(h.ctx, id)
	if err != nil || !found || after.Amount != "197" || after.FeeAmount != "3" || after.GrossAmount != "200" || after.String() != before.String() {
		t.Fatalf("record changed: %+v -> %+v", before, after)
	}
	transfer, err := NewQueryServer(h.keeper).OutboundTransfer(h.ctx, &types.QueryOutboundTransferRequest{RequestId: response.RequestId})
	if err != nil || transfer.Transfer.Amount != "197" {
		t.Fatalf("query: %+v %v", transfer, err)
	}
}

func TestFeeParamsUpdateRules(t *testing.T) {
	h := newBridgeHarness(t)
	collector := h.collector.String()
	hexCollector := common.BytesToAddress(h.collector).Hex()
	tooHigh := types.MaxMinOutboundFee().AddRaw(1).String()
	cases := []struct {
		name string
		msg  types.MsgUpdateFeeParams
		want error
	}{
		{"not the authority", types.MsgUpdateFeeParams{Authority: h.users[0].String(), FeeBps: 10, MinOutboundFee: "1", FeeCollector: collector}, sdkerrors.ErrUnauthorized},
		{"fee above 1 %", types.MsgUpdateFeeParams{Authority: h.authority, FeeBps: 101, MinOutboundFee: "0", FeeCollector: collector}, types.ErrInvalidFeeParams},
		{"minimum above 100 XTC", types.MsgUpdateFeeParams{Authority: h.authority, FeeBps: 10, MinOutboundFee: tooHigh, FeeCollector: collector}, types.ErrInvalidFeeParams},
		{"non-canonical minimum", types.MsgUpdateFeeParams{Authority: h.authority, FeeBps: 10, MinOutboundFee: "01", FeeCollector: collector}, types.ErrInvalidFeeParams},
		{"fee without collector", types.MsgUpdateFeeParams{Authority: h.authority, FeeBps: 10, MinOutboundFee: "0"}, types.ErrInvalidFeeParams},
		{"minimum without collector", types.MsgUpdateFeeParams{Authority: h.authority, MinOutboundFee: "1"}, types.ErrInvalidFeeParams},
		{"bridge module collector", types.MsgUpdateFeeParams{Authority: h.authority, FeeBps: 10, MinOutboundFee: "0", FeeCollector: authtypes.NewModuleAddress(types.ModuleName).String()}, types.ErrInvalidFeeParams},
		{"blocked module collector", types.MsgUpdateFeeParams{Authority: h.authority, FeeBps: 10, MinOutboundFee: "0", FeeCollector: authtypes.NewModuleAddress(harnessFaucet).String()}, types.ErrInvalidFeeParams},
		{"malformed collector", types.MsgUpdateFeeParams{Authority: h.authority, FeeBps: 10, MinOutboundFee: "0", FeeCollector: "0x1234"}, types.ErrInvalidFeeParams},
	}
	for _, tc := range cases {
		if _, err := h.server.UpdateFeeParams(h.ctx, &tc.msg); !errors.Is(err, tc.want) {
			t.Fatalf("%s: %v, want %v", tc.name, err, tc.want)
		}
		if h.ctx.KVStore(h.keeper.storeKey).Has(types.KeyFeeParams) {
			t.Fatalf("%s: stored rejected parameters", tc.name)
		}
	}
	// The caps themselves and a 0x collector (stored in bech32) are accepted.
	if _, err := h.server.UpdateFeeParams(h.ctx, &types.MsgUpdateFeeParams{
		Authority: h.authority, FeeBps: types.MaxFeeBps, MinOutboundFee: types.MaxMinOutboundFee().String(), FeeCollector: hexCollector,
	}); err != nil {
		t.Fatal(err)
	}
	params, err := h.keeper.GetFeeParams(h.ctx)
	if err != nil || params.FeeCollector != collector || params.FeeBps != types.MaxFeeBps {
		t.Fatalf("stored %+v (%v)", params, err)
	}
	// Exported and re-imported with the rest of the bridge state.
	genesis := h.keeper.ExportGenesis(h.ctx)
	if genesis.FeeParams == nil || genesis.FeeParams.String() != params.String() || genesis.Validate() != nil {
		t.Fatalf("exported %+v", genesis.FeeParams)
	}
}

func TestQuoteQuery(t *testing.T) {
	h := newBridgeHarness(t)
	server := NewQueryServer(h.keeper)
	quote := func(direction, amount string) *types.QueryQuoteResponse {
		t.Helper()
		response, err := server.Quote(h.ctx, &types.QueryQuoteRequest{Direction: direction, Amount: amount})
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	if q := quote("xitcoin_to_cronos", "250"); q.Fee != "0" || q.NetAmount != "250" || q.MinimumAmount != "1" {
		t.Fatalf("no commission: %+v", q)
	}
	h.updateFees(t, 100, "3")
	cases := []struct{ direction, amount, fee, net, minimum string }{
		{"cronos_to_xitcoin", "250", "2", "248", "1"},
		{"cronos_to_xitcoin", "99", "0", "99", "1"},
		{"xitcoin_to_cronos", "250", "3", "247", "4"},
		{"xitcoin_to_cronos", "1000", "10", "990", "4"},
		{"xitcoin_to_cronos", "3", "3", "0", "4"},
	}
	for _, tc := range cases {
		q := quote(tc.direction, tc.amount)
		if q.Fee != tc.fee || q.NetAmount != tc.net || q.MinimumAmount != tc.minimum || q.FeeBps != 100 || q.MinOutboundFee != "3" || q.Amount != tc.amount {
			t.Fatalf("%s %s: %+v", tc.direction, tc.amount, q)
		}
	}
	// The quote is what a transfer actually does.
	h.mint(t, 0, "300")
	if _, ctx, err := h.burn("250"); err != nil || lastEvent(t, ctx, "bridge_outbound_burned")["amount"] != quote("xitcoin_to_cronos", "250").NetAmount {
		t.Fatalf("burn disagrees with the quote: %v", err)
	}
	for _, bad := range []types.QueryQuoteRequest{{Direction: "sideways", Amount: "1"}, {Direction: "xitcoin_to_cronos", Amount: "01"}, {Direction: "xitcoin_to_cronos", Amount: "0"}} {
		if _, err := server.Quote(h.ctx, &bad); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	params, err := server.FeeParams(h.ctx, &types.QueryFeeParamsRequest{})
	if err != nil || params.Params.FeeBps != 100 || params.Params.MinOutboundFee != "3" || params.Params.FeeCollector != h.collector.String() {
		t.Fatalf("fee params query: %+v %v", params, err)
	}
}
