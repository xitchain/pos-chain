package cli

import (
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func TestNewTxCmdIncludesBridgeOperations(t *testing.T) {
	cmd := NewTxCmd()
	for _, name := range []string{"submit-attestation", "initiate-outbound", "initialize-route", "pause-route", "resume-route", "update-route", "collect-outbound-fees"} {
		child, _, err := cmd.Find([]string{name})
		if err != nil {
			t.Fatalf("find %s: %v", name, err)
		}
		if child == cmd || child.Name() != name {
			t.Fatalf("missing %s command", name)
		}
	}
}

func TestDecodeSignatures(t *testing.T) {
	valid := strings.Repeat("ab", 65)
	decoded, err := decodeSignatures([]string{"0x" + valid, valid})
	if err != nil {
		t.Fatalf("decode valid signatures: %v", err)
	}
	if len(decoded) != 2 || len(decoded[0]) != 65 || len(decoded[1]) != 65 {
		t.Fatalf("unexpected decoded signatures: %d", len(decoded))
	}
}

func TestDecodeSignaturesRejectsInvalidInput(t *testing.T) {
	valid := strings.Repeat("ab", 65)
	tests := [][]string{
		{valid},
		{valid, valid, valid, valid},
		{valid, "not-hex"},
		{valid, strings.Repeat("ab", 64)},
	}
	for _, values := range tests {
		if _, err := decodeSignatures(values); err == nil {
			t.Fatalf("expected error for %d signatures", len(values))
		}
	}
}

func TestCollectOutboundFeesCmd(t *testing.T) {
	cmd := NewCollectOutboundFeesCmd()
	if err := cmd.Args(cmd, nil); err != nil {
		t.Fatalf("no argument must be accepted: %v", err)
	}
	if err := cmd.Args(cmd, []string{"extra"}); err == nil {
		t.Fatal("an argument must be refused")
	}
	for _, flag := range []string{"from", "fees", "gas", "chain-id", "generate-only"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Fatalf("missing --%s flag", flag)
		}
	}

	submitter := sdk.AccAddress(make([]byte, 20)).String()
	msg, err := newCollectOutboundFeesMsg(submitter)
	if err != nil {
		t.Fatalf("build message: %v", err)
	}
	if msg.Submitter != submitter {
		t.Fatalf("unexpected submitter %q", msg.Submitter)
	}
	if _, err := newCollectOutboundFeesMsg(""); err == nil {
		t.Fatal("an empty submitter must be refused")
	}
}
