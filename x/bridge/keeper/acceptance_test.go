package keeper

import (
	"crypto/ecdsa"
	"errors"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/xitcoin-xtc/pos-chain/x/bridge/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Tests 10, 12 and 17 of docs/bridge-testnet-acceptance.md.

// signedSubmission returns the fixture's default inbound submission, changed
// by mutate, approved by exactly the given keys over the testnet digest.
func (f settlementFixture) signedSubmission(t *testing.T, mutate func(*types.MsgSubmitAttestation), keys ...*ecdsa.PrivateKey) *types.MsgSubmitAttestation {
	t.Helper()
	msg := validBridgeMessage(t, f.config.RouteID, nil)
	if mutate != nil {
		mutate(&msg)
	}
	digest, err := types.SigningDigest(msg.Attestation(), testChainID)
	if err != nil {
		t.Fatal(err)
	}
	msg.Signatures = sign(t, digest, keys...)
	return &msg
}

// deliverSubmission runs a submission like a transaction: its writes are
// committed only when it succeeds.
func (f settlementFixture) deliverSubmission(msg *types.MsgSubmitAttestation) error {
	cache, write := f.ctx.CacheContext()
	if _, err := NewMsgServer(f.keeper).SubmitAttestation(cache, msg); err != nil {
		return err
	}
	write()
	return nil
}

// requireNothingMinted checks that the deposit of msg was neither recorded
// nor minted and that no accounting moved.
func (f settlementFixture) requireNothingMinted(t *testing.T, msg *types.MsgSubmitAttestation, what string) {
	t.Helper()
	id, err := msg.Attestation().ID()
	if err != nil {
		t.Fatal(err)
	}
	if f.keeper.IsProcessed(f.ctx, id) {
		t.Fatalf("%s: rejected attestation was marked processed", what)
	}
	if _, found, err := f.keeper.GetAttestationRecord(f.ctx, id); err != nil || found {
		t.Fatalf("%s: rejected attestation was recorded: found=%v err=%v", what, found, err)
	}
	if f.bank.supply.Sign() != 0 || f.bank.minted != nil {
		t.Fatalf("%s: rejected attestation minted (supply %s)", what, f.bank.supply)
	}
	if got := f.keeper.OutstandingAmount(f.ctx); !got.IsZero() {
		t.Fatalf("%s: outstanding = %s, want 0", what, got)
	}
	if got := f.keeper.DailyUsage(f.ctx, f.config.RouteID); got.Sign() != 0 {
		t.Fatalf("%s: daily usage = %s, want 0", what, got)
	}
}

func (f settlementFixture) requireMintedOnce(t *testing.T, amount, what string) {
	t.Helper()
	if got := f.bank.supply.String(); got != amount {
		t.Fatalf("%s: supply = %s, want %s", what, got, amount)
	}
	if got := f.keeper.OutstandingAmount(f.ctx).String(); got != amount {
		t.Fatalf("%s: outstanding = %s, want %s", what, got, amount)
	}
}

// Test 10: once a signer has been rotated out by update_route_config, its
// approval no longer counts, for settlement or for control actions.
func TestAcceptance10RetiredSignerIsRejectedAfterRotation(t *testing.T) {
	f := newSettlementFixture(t, testChainID)
	retired := f.keys[0]
	replacement, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	outsider, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if got := f.keeper.SignerSetVersion(f.ctx); got != 1 {
		t.Fatalf("signer set version before rotation = %d, want 1", got)
	}

	next := f.config
	next.BridgeSigners = []string{crypto.PubkeyToAddress(replacement.PublicKey).Hex(), f.config.BridgeSigners[1], f.config.BridgeSigners[2]}
	action, signatures := signedConfigActionWithNonce(t, f.config, next, f.keys[1:], 1)
	if err := f.keeper.ApplyRouteConfigUpdate(f.ctx, f.config, action, next, signatures); err != nil {
		t.Fatalf("signer rotation rejected: %v", err)
	}
	if got := f.keeper.SignerSetVersion(f.ctx); got != 2 {
		t.Fatalf("signer set version after rotation = %d, want 2", got)
	}
	f.config = next

	for name, keys := range map[string][]*ecdsa.PrivateKey{
		"retired signer with a current signer": {retired, f.keys[1]},
		"retired signer with the replacement":  {retired, replacement},
		"unknown signer with a current signer": {outsider, f.keys[1]},
	} {
		msg := f.signedSubmission(t, nil, keys...)
		if err := f.deliverSubmission(msg); !errors.Is(err, types.ErrInvalidApprovals) {
			t.Fatalf("%s: error = %v, want %v", name, err, types.ErrInvalidApprovals)
		}
		f.requireNothingMinted(t, msg, name)
	}

	// The retired signer cannot approve a control action either.
	later := next
	later.DailyLimit = "900"
	stale, staleSignatures := signedConfigActionWithNonce(t, next, later, []*ecdsa.PrivateKey{retired, f.keys[1]}, 2)
	if err := f.keeper.ApplyRouteConfigUpdate(f.ctx, next, stale, later, staleSignatures); !errors.Is(err, types.ErrInvalidApprovals) {
		t.Fatalf("control action approved by a retired signer: error = %v", err)
	}

	// The current set still settles, under signer set version 2.
	msg := f.signedSubmission(t, nil, replacement, f.keys[1])
	if err := f.deliverSubmission(msg); err != nil {
		t.Fatalf("attestation from the current signer set rejected: %v", err)
	}
	f.requireMintedOnce(t, "10", "current signer set")
	id, err := msg.Attestation().ID()
	if err != nil {
		t.Fatal(err)
	}
	record, found, err := f.keeper.GetAttestationRecord(f.ctx, id)
	if err != nil || !found || record.SignerSetVersion != 2 {
		t.Fatalf("record = %+v found=%v err=%v, want signer set version 2", record, found, err)
	}
}

// Test 12: the guardian can pause, and nothing else.
func TestAcceptance12GuardianCannotResumeMintBurnOrRelease(t *testing.T) {
	t.Run("resume", func(t *testing.T) {
		ctx, k, config, keys, guardian := controlServerSetup(t)
		server := NewMsgServer(k)
		submitter := sdk.AccAddress(make([]byte, 20)).String()
		pause := types.GuardianPauseAction{RouteID: config.RouteID, Nonce: 1, ExpiresUnix: 1800003600}
		pauseDigest, err := types.GuardianPauseDigest(pause, testChainID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := server.EmergencyPauseRoute(ctx, &types.MsgEmergencyPauseRoute{
			Submitter: submitter, RouteId: config.RouteID, Nonce: pause.Nonce, ExpiresUnix: pause.ExpiresUnix,
			GuardianSignature: sign(t, pauseDigest, guardian)[0],
		}); err != nil {
			t.Fatalf("guardian pause rejected: %v", err)
		}

		payloadHash, err := RouteStatePayloadHash(config, RouteState{Paused: false})
		if err != nil {
			t.Fatal(err)
		}
		action := types.ControlAction{RouteID: config.RouteID, Action: types.ActionResumeRoute, PayloadHash: common.BytesToHash(payloadHash[:]).Hex(), Nonce: 1, NotBeforeUnix: 1800000000, ExpiresUnix: 1800003600}
		resumeDigest, err := types.ControlDigest(action, testChainID)
		if err != nil {
			t.Fatal(err)
		}
		// Guardian signatures over the resume digest, and the guardian pause
		// signature reused as a resume approval.
		for name, signatures := range map[string][][]byte{
			"guardian alone":                       sign(t, resumeDigest, guardian),
			"guardian twice":                       sign(t, resumeDigest, guardian, guardian),
			"guardian with one bridge signer":      sign(t, resumeDigest, guardian, keys[0]),
			"guardian pause signature as approval": append(sign(t, pauseDigest, guardian), sign(t, resumeDigest, keys[0])...),
		} {
			msg := &types.MsgResumeRoute{Submitter: submitter, RouteId: config.RouteID, Nonce: action.Nonce, NotBeforeUnix: action.NotBeforeUnix, ExpiresUnix: action.ExpiresUnix, Signatures: signatures}
			if _, err := server.ResumeRoute(ctx, msg); err == nil {
				t.Fatalf("%s: resume accepted", name)
			}
			if state, err := k.GetRouteState(ctx); err != nil || !state.Paused {
				t.Fatalf("%s: route no longer paused: state=%+v err=%v", name, state, err)
			}
			if err := k.RequireRouteAvailable(ctx, config); err != ErrRoutePaused {
				t.Fatalf("%s: route availability = %v, want %v", name, err, ErrRoutePaused)
			}
		}

		// The rejected attempts consumed no control nonce: two bridge
		// signers still resume with nonce 1.
		msg := &types.MsgResumeRoute{Submitter: submitter, RouteId: config.RouteID, Nonce: action.Nonce, NotBeforeUnix: action.NotBeforeUnix, ExpiresUnix: action.ExpiresUnix, Signatures: sign(t, resumeDigest, keys[0], keys[1])}
		if _, err := server.ResumeRoute(ctx, msg); err != nil {
			t.Fatalf("bridge signer resume rejected: %v", err)
		}
	})

	t.Run("mint", func(t *testing.T) {
		f := newSettlementFixture(t, testChainID)
		guardian, err := crypto.GenerateKey()
		if err != nil {
			t.Fatal(err)
		}
		f.config.Guardian = crypto.PubkeyToAddress(guardian.PublicKey).Hex()
		if err := f.keeper.SetRouteConfig(f.ctx, f.config); err != nil {
			t.Fatal(err)
		}
		for name, keys := range map[string][]*ecdsa.PrivateKey{
			"guardian alone":                  {guardian},
			"guardian twice":                  {guardian, guardian},
			"guardian with one bridge signer": {guardian, f.keys[0]},
		} {
			msg := f.signedSubmission(t, nil, keys...)
			if err := f.deliverSubmission(msg); err == nil {
				t.Fatalf("%s: guardian approval counted toward settlement", name)
			}
			f.requireNothingMinted(t, msg, name)
		}

		// A guardian pause moves no asset and no accounting.
		pause := types.GuardianPauseAction{RouteID: f.config.RouteID, Nonce: 1, ExpiresUnix: 1800003600}
		digest, err := types.GuardianPauseDigest(pause, testChainID)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.keeper.PauseRoute(f.ctx, f.config, pause, sign(t, digest, guardian)[0]); err != nil {
			t.Fatalf("guardian pause rejected: %v", err)
		}
		if f.bank.supply.Sign() != 0 || f.bank.minted != nil || f.bank.burned != nil || !f.keeper.OutstandingAmount(f.ctx).IsZero() {
			t.Fatal("guardian pause changed supply or outstanding amount")
		}
	})

	t.Run("burn", func(t *testing.T) {
		t.Skip("not applicable on this chain: MsgInitiateOutboundTransfer carries no approval signatures; " +
			"its only signer is the Cosmos transaction signer `sender` (cosmos.msg.v1.signer), and the keeper burns " +
			"from that account only. The guardian key is an EVM key used solely for the guardian-pause digest and " +
			"cannot sign a Cosmos transaction for another account. Releasing collateral happens on Cronos, not here.")
	})
}

// Test 17: an expired approval is rejected without being recorded; the same
// deposit re-issued with a new deadline mints exactly once.
func TestAcceptance17ExpiredApprovalReissuedMintsExactlyOnce(t *testing.T) {
	f := newSettlementFixture(t, testChainID)
	const firstDeadline = 1800000600
	expired := f.signedSubmission(t, func(m *types.MsgSubmitAttestation) { m.DeadlineUnix = firstDeadline }, f.keys[0], f.keys[1])
	f.ctx = f.ctx.WithBlockTime(time.Unix(firstDeadline+1, 0))

	if err := f.deliverSubmission(expired); err != types.ErrAttestationExpired {
		t.Fatalf("expired approval error = %v, want %v", err, types.ErrAttestationExpired)
	}
	f.requireNothingMinted(t, expired, "expired approval")

	reissued := f.signedSubmission(t, func(m *types.MsgSubmitAttestation) { m.DeadlineUnix = firstDeadline + 3600 }, f.keys[1], f.keys[2])
	expiredID, err := expired.Attestation().ID()
	if err != nil {
		t.Fatal(err)
	}
	reissuedID, err := reissued.Attestation().ID()
	if err != nil {
		t.Fatal(err)
	}
	if expiredID != reissuedID {
		t.Fatal("re-issued approval does not name the same source deposit")
	}
	if err := f.deliverSubmission(reissued); err != nil {
		t.Fatalf("re-issued approval rejected: %v", err)
	}
	f.requireMintedOnce(t, "10", "re-issued approval")
	record, found, err := f.keeper.GetAttestationRecord(f.ctx, reissuedID)
	if err != nil || !found || record.DeadlineUnix != firstDeadline+3600 {
		t.Fatalf("record = %+v found=%v err=%v, want the re-issued deadline", record, found, err)
	}

	again := f.signedSubmission(t, func(m *types.MsgSubmitAttestation) { m.DeadlineUnix = firstDeadline + 7200 }, f.keys[0], f.keys[2])
	for name, check := range map[string]struct {
		msg  *types.MsgSubmitAttestation
		want error
	}{
		"same re-issued approval":   {reissued, ErrAttestationAlreadyProcessed},
		"third deadline":            {again, ErrAttestationAlreadyProcessed},
		"original expired approval": {expired, types.ErrAttestationExpired},
	} {
		if err := f.deliverSubmission(check.msg); err != check.want {
			t.Fatalf("%s: error = %v, want %v", name, err, check.want)
		}
	}
	f.requireMintedOnce(t, "10", "after replays")
	if got := f.keeper.DailyUsage(f.ctx, f.config.RouteID).String(); got != "10" {
		t.Fatalf("daily usage = %s, want 10", got)
	}
}
