package types

import (
	"errors"
	"math/big"
	"testing"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func feeTestCollector() string { return sdk.AccAddress(make([]byte, 20)).String() }

func TestFeeParamsCaps(t *testing.T) {
	collector := feeTestCollector()
	valid := []FeeParams{
		ZeroFeeParams(),
		{MinOutboundFee: ""},
		{FeeBps: DefaultFeeBps, MinOutboundFee: DefaultMinOutboundFee().String(), FeeCollector: collector},
		{FeeBps: MaxFeeBps, MinOutboundFee: MaxMinOutboundFee().String(), FeeCollector: collector},
		{FeeBps: 0, MinOutboundFee: "0", FeeCollector: collector},
	}
	for _, params := range valid {
		if err := params.Validate(); err != nil {
			t.Fatalf("%+v: %v", params, err)
		}
	}
	invalid := []FeeParams{
		{FeeBps: MaxFeeBps + 1, MinOutboundFee: "0", FeeCollector: collector},
		{FeeBps: 10, MinOutboundFee: MaxMinOutboundFee().AddRaw(1).String(), FeeCollector: collector},
		{FeeBps: 10, MinOutboundFee: "-1", FeeCollector: collector},
		{FeeBps: 10, MinOutboundFee: "1e18", FeeCollector: collector},
		{FeeBps: 10, MinOutboundFee: "0"},
		{FeeBps: 0, MinOutboundFee: "1"},
		{FeeBps: 10, MinOutboundFee: "0", FeeCollector: "0x0000000000000000000000000000000000000001"}, // not stored in bech32
		{FeeBps: 10, MinOutboundFee: "0", FeeCollector: "cosmos1invalid"},
	}
	for _, params := range invalid {
		if err := params.Validate(); !errors.Is(err, ErrInvalidFeeParams) {
			t.Fatalf("%+v: %v", params, err)
		}
	}
	if MaxMinOutboundFee().String() != "100000000000000000000" || DefaultMinOutboundFee().String() != "1000000000000000000" || DefaultFeeBps != 10 {
		t.Fatal("default or cap changed")
	}
}

func TestNormalizeFeeCollector(t *testing.T) {
	bech32, err := NormalizeFeeCollector("0x00000000000000000000000000000000000000AB")
	if err != nil || bech32 != sdk.AccAddress(append(make([]byte, 19), 0xab)).String() {
		t.Fatalf("%s %v", bech32, err)
	}
	if again, err := NormalizeFeeCollector(bech32); err != nil || again != bech32 {
		t.Fatalf("%s %v", again, err)
	}
	for _, bad := range []string{"0x12", "0xZZ00000000000000000000000000000000000000", "xtc1"} {
		if _, err := NormalizeFeeCollector(bad); !errors.Is(err, ErrInvalidFeeParams) {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}

func TestQuoteRounding(t *testing.T) {
	params := FeeParams{FeeBps: 10, MinOutboundFee: DefaultMinOutboundFee().String(), FeeCollector: feeTestCollector()}
	xtc := func(n int64) sdkmath.Int { return sdkmath.NewIntWithDecimal(n, 18) }
	cases := []struct {
		inbound      bool
		amount       sdkmath.Int
		fee, net     sdkmath.Int
		minimumGross sdkmath.Int
	}{
		// Inbound: 0.10 % rounded down, no minimum.
		{true, sdkmath.NewInt(999), sdkmath.ZeroInt(), sdkmath.NewInt(999), sdkmath.OneInt()},
		{true, sdkmath.NewInt(1999), sdkmath.OneInt(), sdkmath.NewInt(1998), sdkmath.OneInt()},
		{true, xtc(1000), xtc(1), xtc(999), sdkmath.OneInt()},
		// Outbound: max(1 XTC, 0.10 %); minimum gross = 1 XTC + 1 base unit.
		{false, xtc(500), xtc(1), xtc(499), xtc(1).AddRaw(1)},
		{false, xtc(1000), xtc(1), xtc(999), xtc(1).AddRaw(1)},
		{false, xtc(1000).AddRaw(9999), xtc(1).AddRaw(9), xtc(999).AddRaw(9990), xtc(1).AddRaw(1)},
		{false, xtc(5000), xtc(5), xtc(4995), xtc(1).AddRaw(1)},
		{false, xtc(1), xtc(1), sdkmath.ZeroInt(), xtc(1).AddRaw(1)},
		{false, xtc(1).AddRaw(1), xtc(1), sdkmath.OneInt(), xtc(1).AddRaw(1)},
	}
	for _, tc := range cases {
		quote, err := params.OutboundQuote(tc.amount)
		if tc.inbound {
			quote, err = params.InboundQuote(tc.amount)
		}
		if err != nil || !quote.Fee.Equal(tc.fee) || !quote.Net.Equal(tc.net) || !quote.Minimum.Equal(tc.minimumGross) || !quote.Gross.Equal(tc.amount) {
			t.Fatalf("inbound=%v %s: %+v (%v), want fee %s net %s", tc.inbound, tc.amount, quote, err, tc.fee, tc.net)
		}
		if quote.Net.IsPositive() && !quote.Net.Add(quote.Fee).Equal(tc.amount) {
			t.Fatalf("net + fee != gross for %s", tc.amount)
		}
	}
	// The largest amount the bridge accepts does not overflow.
	maxAmount := sdkmath.NewIntFromBigInt(new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1)))
	params.FeeBps = MaxFeeBps
	quote, err := params.InboundQuote(maxAmount)
	if err != nil || !quote.Net.Add(quote.Fee).Equal(maxAmount) {
		t.Fatalf("max amount: %+v %v", quote, err)
	}
	// Invalid parameters never produce a quote.
	if _, err := (FeeParams{FeeBps: MaxFeeBps + 1}).InboundQuote(xtc(1)); !errors.Is(err, ErrInvalidFeeParams) {
		t.Fatal(err)
	}
}

func TestOutboundTransferRecordFeeFields(t *testing.T) {
	record := validOutboundTransfer()
	if err := record.Validate(); err != nil {
		t.Fatal(err)
	}
	withFee := record
	withFee.GrossAmount, withFee.FeeAmount = "28", "3"
	if err := withFee.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{"28", ""}, {"", "3"}, {"29", "3"}, {"28", "03"}, {"0", "0"}} {
		broken := record
		broken.GrossAmount, broken.FeeAmount = bad[0], bad[1]
		if broken.Validate() == nil {
			t.Fatalf("gross %q fee %q accepted", bad[0], bad[1])
		}
	}
}

// MaxOutboundGross agrees with a brute-force search.
func TestMaxOutboundGross(t *testing.T) {
	for _, params := range []FeeParams{
		ZeroFeeParams(),
		{FeeBps: 100, MinOutboundFee: "3", FeeCollector: feeTestCollector()},
		{FeeBps: 10, MinOutboundFee: "0", FeeCollector: feeTestCollector()},
		{FeeBps: 0, MinOutboundFee: "7", FeeCollector: feeTestCollector()},
	} {
		for netCap := int64(0); netCap <= 300; netCap++ {
			want := int64(0)
			for gross := int64(1); gross <= 2*netCap+20; gross++ {
				quote, err := params.OutboundQuote(sdkmath.NewInt(gross))
				if err != nil {
					t.Fatal(err)
				}
				if quote.Net.IsPositive() && quote.Net.Int64() <= netCap {
					want = gross
				}
			}
			got, err := params.MaxOutboundGross(sdkmath.NewInt(netCap))
			if err != nil || got.Int64() != want {
				t.Fatalf("%+v cap %d: got %s, want %d (%v)", params, netCap, got, want, err)
			}
		}
	}
	// The largest cap does not overflow.
	maxAmount := sdkmath.NewIntFromBigInt(new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1)))
	params := FeeParams{FeeBps: 100, MinOutboundFee: "3", FeeCollector: feeTestCollector()}
	if got, err := params.MaxOutboundGross(maxAmount); err != nil || !got.Equal(maxAmount) {
		t.Fatalf("max cap: %s %v", got, err)
	}
}
