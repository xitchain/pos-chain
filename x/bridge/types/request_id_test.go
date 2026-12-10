package types

import (
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"

	sdkmath "cosmossdk.io/math"
)

// OutboundRequestID is the Cronos sourceBurnId. Its format is relied on by
// the vault (one release per sourceBurnId), by the stored outbound transfer
// records (keyed by it) and by burns already made on the testnet, so it is
// pinned here: any change must be deliberate and coordinated.
func TestOutboundRequestIDFormatIsPinned(t *testing.T) {
	sender := "xtc1yg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3z97g2qj"
	destination := common.HexToAddress("0x00000000000000000000000000000000000000C5")
	id := OutboundRequestID(recordRouteID, sender, destination, sdkmath.NewInt(25), 1)
	want := sha256.Sum256([]byte(recordRouteID + "\x00" + sender + "\x00" + "0x00000000000000000000000000000000000000c5" + "\x00" + "25" + "\x00" + "1"))
	if id != want {
		t.Fatalf("request ID format changed: %x, want %x", id, want)
	}
}

// The request ID contains no Xitcoin chain ID. Two Xitcoin networks get
// distinct request IDs for otherwise identical burns only through their route
// IDs: on Xitcoin the route ID is the Cronos bytes32 route ID, which is
// derived from a route label that names the Xitcoin chain (on the testnet
// "XTC:CRONOS-TESTNET:338:XITCOIN-TESTNET-V2-1"), and each route has its own
// vault, which records each sourceBurnId once.
func TestOutboundRequestIDIsUniquePerRoute(t *testing.T) {
	sender := "xtc1yg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3z97g2qj"
	destination := common.HexToAddress("0x00000000000000000000000000000000000000C5")
	amount := sdkmath.NewInt(25)
	routes := []string{
		recordRouteID, // xitcoin-testnet-v2-1
		"0x" + strings.Repeat("11", 32),
		"cronos-xitcoin-xtc-v1",
	}
	seen := map[[32]byte]string{}
	for _, route := range routes {
		for nonce := uint64(1); nonce <= 3; nonce++ {
			id := OutboundRequestID(route, sender, destination, amount, nonce)
			if other, exists := seen[id]; exists {
				t.Fatalf("route %s nonce %d collides with %s", route, nonce, other)
			}
			seen[id] = route
		}
	}
	// The fields are joined with NUL bytes, which none of them can contain
	// on chain (route IDs are [a-z0-9_-], senders bech32, the destination and
	// numbers canonical), so no two field tuples share an ID.
	if !validRouteID(recordRouteID) || validRouteID("route\x00id") {
		t.Fatal("route ID validation must exclude NUL")
	}
}
