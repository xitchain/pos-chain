package keeper

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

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
	// The commission is held by the module, not paid yet.
	if got := h.balance(h.collector); got.Sign() != 0 {
		t.Fatalf("collector received %s before the transfer completed", got)
	}
	if got := h.balance(authtypes.NewModuleAddress(types.ModuleName)); got.Int64() != 3 {
		t.Fatalf("module holds %s, want the held 3", got)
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
	if h.balance(h.users[0]).Cmp(balance) != 0 || h.balance(h.collector).Cmp(collector) != 0 || h.keeper.OutboundNonce(h.ctx) != nonce ||
		len(mustEscrows(h)) != 0 {
		t.Fatal("a refused burn changed balances, the nonce or the held commissions")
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

func (h *bridgeHarness) collect(t *testing.T) (*types.MsgCollectOutboundFeesResponse, sdk.Context) {
	t.Helper()
	ctx := h.ctx.WithEventManager(sdk.NewEventManager())
	response, err := h.server.CollectOutboundFees(ctx, &types.MsgCollectOutboundFees{Submitter: h.users[2].String()})
	if err != nil {
		t.Fatal(err)
	}
	return response, ctx
}

func TestOutboundCommissionIsHeldUntilItMatures(t *testing.T) {
	h := newBridgeHarness(t)
	h.mint(t, 0, "300")
	h.updateFees(t, 100, "3")
	module := authtypes.NewModuleAddress(types.ModuleName)
	start := h.now()
	response, _, err := h.burn("250")
	if err != nil {
		t.Fatal(err)
	}
	escrows := mustEscrows(h)
	if len(escrows) != 1 || escrows[0].RequestId != "0x"+response.RequestId || escrows[0].Fee != "3" ||
		escrows[0].MaturesUnix != start+types.OutboundFeeHoldSeconds {
		t.Fatalf("held commissions %+v", escrows)
	}
	// One second before maturity: nothing is paid.
	h.ctx = h.ctx.WithBlockTime(time.Unix(start+types.OutboundFeeHoldSeconds-1, 0).UTC())
	if r, _ := h.collect(t); r.Count != 0 || r.Amount != "0" || h.balance(h.collector).Sign() != 0 || h.balance(module).Int64() != 3 {
		t.Fatalf("paid before maturity: %+v", r)
	}
	// At maturity anyone can have it paid.
	h.ctx = h.ctx.WithBlockTime(time.Unix(start+types.OutboundFeeHoldSeconds, 0).UTC())
	r, ctx := h.collect(t)
	if r.Count != 1 || r.Amount != "3" || lastEvent(t, ctx, "bridge_outbound_fee_collected")["fee_collector"] != h.collector.String() {
		t.Fatalf("collection %+v", r)
	}
	if h.balance(h.collector).Int64() != 3 || h.balance(module).Sign() != 0 || len(mustEscrows(h)) != 0 {
		t.Fatal("the matured commission was not paid")
	}
	if r, _ := h.collect(t); r.Count != 0 {
		t.Fatalf("paid twice: %+v", r)
	}
}

// A held commission goes to the collector in force when it is paid: replacing
// a compromised collector redirects everything still held. Without a
// collector nothing is paid and the commissions stay held.
func TestHeldCommissionsGoToTheCurrentCollector(t *testing.T) {
	h := newBridgeHarness(t)
	h.mint(t, 0, "300")
	h.updateFees(t, 100, "3")
	start := h.now()
	if _, _, err := h.burn("250"); err != nil {
		t.Fatal(err)
	}
	h.ctx = h.ctx.WithBlockTime(time.Unix(start+types.OutboundFeeHoldSeconds, 0).UTC())
	h.updateFees(t, 0, "0") // no collector
	if r, _ := h.collect(t); r.Count != 0 || len(mustEscrows(h)) != 1 {
		t.Fatalf("paid without a collector: %+v", r)
	}
	replacement := h.users[1]
	before := h.balance(replacement)
	if _, err := h.server.UpdateFeeParams(h.ctx, &types.MsgUpdateFeeParams{Authority: h.authority, FeeBps: 100, MinOutboundFee: "3", FeeCollector: replacement.String()}); err != nil {
		t.Fatal(err)
	}
	if r, _ := h.collect(t); r.Count != 1 {
		t.Fatalf("collection %+v", r)
	}
	if got := new(big.Int).Sub(h.balance(replacement), before); got.Int64() != 3 || h.balance(h.collector).Sign() != 0 {
		t.Fatalf("the replacement collector received %s", got)
	}
}

// A payout that fails is deferred and reported; it never blocks the others.
func TestFailedPayoutDoesNotBlockTheOthers(t *testing.T) {
	h := newBridgeHarness(t)
	h.mint(t, 0, "300")
	h.mint(t, 1, "300")
	h.updateFees(t, 100, "5")
	start := h.now()
	if _, _, err := h.burn("250"); err != nil { // fee 5, held first
		t.Fatal(err)
	}
	h.updateFees(t, 100, "3")
	if _, _, err := h.burn("100"); err != nil { // fee 3
		t.Fatal(err)
	}
	// The module account loses 4 of the 8 held: only the 3 can be paid.
	module := authtypes.NewModuleAddress(types.ModuleName)
	if err := h.bank.SendCoinsFromModuleToAccount(h.ctx, types.ModuleName, h.users[2], sdk.NewCoins(sdk.NewInt64Coin(harnessDenom, 4))); err != nil {
		t.Fatal(err)
	}
	h.ctx = h.ctx.WithBlockTime(time.Unix(start+types.OutboundFeeHoldSeconds, 0).UTC())
	r, ctx := h.collect(t)
	if r.Count != 1 || r.Amount != "3" || h.balance(h.collector).Int64() != 3 {
		t.Fatalf("collection %+v, collector %s", r, h.balance(h.collector))
	}
	failed := lastEvent(t, ctx, "bridge_outbound_fee_payout_failed")
	retry := start + types.OutboundFeeHoldSeconds + feePayoutRetrySeconds
	if failed["fee"] != "5" || failed["retry_unix"] != fmt.Sprintf("%d", retry) {
		t.Fatalf("failure event %v", failed)
	}
	if escrows := mustEscrows(h); len(escrows) != 1 || escrows[0].Fee != "5" || escrows[0].MaturesUnix != retry {
		t.Fatalf("held %+v", escrows)
	}
	// Restored and a day later, it is paid.
	if err := h.bank.SendCoinsFromAccountToModule(h.ctx, h.users[2], types.ModuleName, sdk.NewCoins(sdk.NewInt64Coin(harnessDenom, 4))); err != nil {
		t.Fatal(err)
	}
	if r, _ := h.collect(t); r.Count != 0 {
		t.Fatalf("retried before the deferral: %+v", r)
	}
	h.ctx = h.ctx.WithBlockTime(time.Unix(retry, 0).UTC())
	if r, _ := h.collect(t); r.Count != 1 || h.balance(h.collector).Int64() != 8 || h.balance(module).Sign() != 0 {
		t.Fatalf("retry %+v", r)
	}
}

// Bridge transfers never pay held commissions: only MsgCollectOutboundFees
// does, so users never pay gas for it.
func TestTransfersDoNotPayHeldCommissions(t *testing.T) {
	h := newBridgeHarness(t)
	h.mint(t, 0, "300")
	h.updateFees(t, 100, "3")
	start := h.now()
	if _, _, err := h.burn("100"); err != nil {
		t.Fatal(err)
	}
	h.ctx = h.ctx.WithBlockTime(time.Unix(start+types.OutboundFeeHoldSeconds+60, 0).UTC())
	h.mint(t, 1, "100")
	if _, _, err := h.burn("100"); err != nil {
		t.Fatal(err)
	}
	// Only the inbound 1 % of 100 reached the collector.
	if got := h.balance(h.collector).Int64(); got != 1 || len(mustEscrows(h)) != 2 {
		t.Fatalf("collector holds %d, held %d", got, len(mustEscrows(h)))
	}
}

func TestHeldCommissionsSurviveGenesisExport(t *testing.T) {
	h := newBridgeHarness(t)
	h.mint(t, 0, "300")
	h.updateFees(t, 100, "3")
	if _, _, err := h.burn("200"); err != nil {
		t.Fatal(err)
	}
	genesis := h.keeper.ExportGenesis(h.ctx)
	if len(genesis.OutboundFeeEscrows) != 1 || genesis.Validate() != nil {
		t.Fatalf("exported %+v (%v)", genesis.OutboundFeeEscrows, genesis.Validate())
	}
	duplicate := genesis
	duplicate.OutboundFeeEscrows = append(duplicate.OutboundFeeEscrows, genesis.OutboundFeeEscrows[0])
	if duplicate.Validate() == nil {
		t.Fatal("a duplicate held commission was accepted")
	}
	broken := genesis
	broken.OutboundFeeEscrows = []types.OutboundFeeEscrow{{RequestId: genesis.OutboundFeeEscrows[0].RequestId, Fee: "0", MaturesUnix: 1}}
	if broken.Validate() == nil {
		t.Fatal("a zero held commission was accepted")
	}
	// The module account must hold at least the held commissions.
	unfunded := newBridgeHarness(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("held commissions without the funds were imported")
			}
		}()
		unfunded.keeper.InitGenesis(unfunded.ctx, genesis)
	}()
	imported := newBridgeHarness(t)
	if err := imported.bank.MintCoins(imported.ctx, types.ModuleName, sdk.NewCoins(sdk.NewInt64Coin(harnessDenom, 3))); err != nil {
		t.Fatal(err)
	}
	imported.keeper.InitGenesis(imported.ctx, genesis)
	if escrows := mustEscrows(imported); len(escrows) != 1 || escrows[0].String() != genesis.OutboundFeeEscrows[0].String() {
		t.Fatalf("imported %+v", escrows)
	}
}

// An inbound commission is taken only by the mint: a deposit the chain
// refuses (here above the per-transfer limit), which the operators refund
// in full on Cronos, pays nothing.
func TestRefusedInboundDepositPaysNoCommission(t *testing.T) {
	h := newBridgeHarness(t)
	h.updateFees(t, 100, "3")
	before := h.snapshot()
	msg := h.attestationMsg(0, "301", h.users[0])
	h.signAttestation(&msg, testChainID, h.signers[0], h.signers[1])
	if _, err := h.server.SubmitAttestation(h.ctx, &msg); !errors.Is(err, types.ErrTransferLimitExceeded) {
		t.Fatalf("over-limit deposit: %v", err)
	}
	h.requireUnchanged("refused deposit", before)
	if h.balance(h.collector).Sign() != 0 {
		t.Fatal("a refused deposit paid a commission")
	}
}

func TestQuoteReportsTodaysRoom(t *testing.T) {
	h := newBridgeHarness(t) // max transfer 300, daily 1000, outstanding cap 2500
	server := NewQueryServer(h.keeper)
	quote := func(direction, amount string) *types.QueryQuoteResponse {
		t.Helper()
		response, err := server.Quote(h.ctx, &types.QueryQuoteRequest{Direction: direction, Amount: amount})
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	h.updateFees(t, 100, "3")
	q := quote("cronos_to_xitcoin", "10")
	if q.MaxTransferAmount != "300" || q.DailyRemainingAmount != "1000" || q.MaxAmountToday != "300" || q.FeeHoldSeconds != 0 {
		t.Fatalf("inbound, fresh day: %+v", q)
	}
	// Nothing is bridged yet: nothing can go out.
	if q := quote("xitcoin_to_cronos", "10"); q.MaxAmountToday != "0" || q.FeeHoldSeconds != types.OutboundFeeHoldSeconds {
		t.Fatalf("outbound without outstanding: %+v", q)
	}
	for i, amount := range []string{"300", "300", "300"} {
		h.mint(t, byte(i), amount)
	}
	if q := quote("cronos_to_xitcoin", "10"); q.DailyRemainingAmount != "100" || q.MaxAmountToday != "100" {
		t.Fatalf("inbound after 900: %+v", q)
	}
	// Outbound: the limits count the net, the sender pays net + commission.
	// Net cap 300: gross 303 gives fee max(3, 3) = 3, net 300.
	q = quote("xitcoin_to_cronos", "10")
	if q.MaxTransferAmount != "300" || q.DailyRemainingAmount != "1000" || q.MaxAmountToday != "303" {
		t.Fatalf("outbound: %+v", q)
	}
	if _, _, err := h.burn(q.MaxAmountToday); err != nil {
		t.Fatalf("burn of the quoted maximum: %v", err)
	}
	if _, _, err := h.burn("304"); !errors.Is(err, types.ErrTransferLimitExceeded) {
		t.Fatalf("burn above the quoted maximum: %v", err)
	}
	// The daily room in the outbound direction shrinks by the net amount.
	if q := quote("xitcoin_to_cronos", "10"); q.DailyRemainingAmount != "700" {
		t.Fatalf("outbound after a 300 net burn: %+v", q)
	}
}
