package types

import (
	"errors"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"

	errorsmod "cosmossdk.io/errors"
	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

const (
	// FeeBpsDenominator is the basis-point denominator: fee_bps / 10000.
	FeeBpsDenominator = 10_000
	// MaxFeeBps is the on-chain cap of fee_bps: 1 %.
	MaxFeeBps uint32 = 100
	// DefaultFeeBps is the commission set by the xitcoin-bridge-hardening-v3
	// upgrade: 0.10 %.
	DefaultFeeBps uint32 = 10
)

// OutboundFeeHoldSeconds is how long an outbound commission stays held by
// the bridge module before it is paid to the fee collector: 7 days.
//
// The commission is earned only when the transfer completes. The chain does
// not learn when the Cronos vault releases a burn, and Xitcoin has no
// outbound refund: an approval that expires is re-issued and the release is
// retried until it succeeds. Holding the commission keeps it, together with
// the burned amount, recoverable in full (gross) for a week if a transfer
// ever had to be returned by a chain upgrade, and keeps it out of the
// collector until then.
const OutboundFeeHoldSeconds int64 = 7 * 86400

// MaxMinOutboundFee is the on-chain cap of min_outbound_fee: 100 XTC.
func MaxMinOutboundFee() sdkmath.Int { return sdkmath.NewIntWithDecimal(100, 18) }

// DefaultMinOutboundFee is the minimum outbound commission set by the
// xitcoin-bridge-hardening-v3 upgrade: 1 XTC.
func DefaultMinOutboundFee() sdkmath.Int { return sdkmath.NewIntWithDecimal(1, 18) }

// ZeroFeeParams charge no commission: the state of a chain that never set
// commission parameters.
func ZeroFeeParams() FeeParams { return FeeParams{MinOutboundFee: "0"} }

// NormalizeFeeCollector accepts a bech32 account address or a 0x-prefixed
// EVM address and returns the canonical bech32 form ("" stays "").
func NormalizeFeeCollector(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if strings.HasPrefix(value, "0x") || strings.HasPrefix(value, "0X") {
		if !common.IsHexAddress(value) {
			return "", errorsmod.Wrap(ErrInvalidFeeParams, "invalid fee collector address")
		}
		return sdk.AccAddress(common.HexToAddress(value).Bytes()).String(), nil
	}
	address, err := sdk.AccAddressFromBech32(value)
	if err != nil {
		return "", errorsmod.Wrap(ErrInvalidFeeParams, "invalid fee collector address")
	}
	return address.String(), nil
}

// MinOutboundFeeAmount parses min_outbound_fee ("" means 0).
func (p FeeParams) MinOutboundFeeAmount() (sdkmath.Int, error) {
	if p.MinOutboundFee == "" {
		return sdkmath.ZeroInt(), nil
	}
	value, err := ParseNonNegativeAmount(p.MinOutboundFee)
	if err != nil {
		return sdkmath.Int{}, errorsmod.Wrap(ErrInvalidFeeParams, "min outbound fee must be a canonical decimal integer")
	}
	return value, nil
}

// Charges reports whether a commission can be charged.
func (p FeeParams) Charges() bool {
	minimum, err := p.MinOutboundFeeAmount()
	return p.FeeBps > 0 || (err == nil && minimum.IsPositive())
}

// Validate checks the caps (fee_bps <= 1 %, min_outbound_fee <= 100 XTC)
// and that a commission always has a collector spelled in canonical bech32.
// Whether the collector is a module or blocked account is checked by the
// keeper, which knows the blocked addresses.
func (p FeeParams) Validate() error {
	if p.FeeBps > MaxFeeBps {
		return errorsmod.Wrapf(ErrInvalidFeeParams, "fee_bps %d exceeds the cap of %d (1 %%)", p.FeeBps, MaxFeeBps)
	}
	minimum, err := p.MinOutboundFeeAmount()
	if err != nil {
		return err
	}
	if minimum.GT(MaxMinOutboundFee()) {
		return errorsmod.Wrapf(ErrInvalidFeeParams, "min outbound fee %s exceeds the cap of %s", minimum, MaxMinOutboundFee())
	}
	if p.FeeCollector == "" {
		if p.Charges() {
			return errorsmod.Wrap(ErrInvalidFeeParams, "a fee collector is required when a commission is charged")
		}
		return nil
	}
	canonical, err := NormalizeFeeCollector(p.FeeCollector)
	if err != nil {
		return err
	}
	if canonical != p.FeeCollector {
		return errorsmod.Wrap(ErrInvalidFeeParams, "fee collector must be spelled in canonical bech32")
	}
	return nil
}

// Quote is the commission of one transfer: Fee goes to the fee collector,
// Net to the recipient (minted inbound, released by the Cronos vault
// outbound). Minimum is the smallest gross amount the direction accepts.
type Quote struct {
	Gross, Fee, Net, Minimum sdkmath.Int
}

// InboundQuote: fee = floor(amount * fee_bps / 10000), no minimum.
func (p FeeParams) InboundQuote(amount sdkmath.Int) (Quote, error) {
	if err := p.Validate(); err != nil {
		return Quote{}, err
	}
	fee := p.proportionalFee(amount)
	return Quote{Gross: amount, Fee: fee, Net: amount.Sub(fee), Minimum: sdkmath.OneInt()}, nil
}

// OutboundQuote: fee = max(min_outbound_fee, floor(amount * fee_bps /
// 10000)). Since fee_bps <= 1 %, the amount is accepted exactly when it
// exceeds min_outbound_fee, so Minimum = min_outbound_fee + 1. Net is zero
// for a refused amount.
func (p FeeParams) OutboundQuote(amount sdkmath.Int) (Quote, error) {
	if err := p.Validate(); err != nil {
		return Quote{}, err
	}
	minimum, err := p.MinOutboundFeeAmount()
	if err != nil {
		return Quote{}, err
	}
	fee := sdkmath.MaxInt(minimum, p.proportionalFee(amount))
	net := sdkmath.ZeroInt()
	if amount.GT(fee) {
		net = amount.Sub(fee)
	}
	return Quote{Gross: amount, Fee: fee, Net: net, Minimum: minimum.AddRaw(1)}, nil
}

// proportionalFee is floor(amount * fee_bps / 10000), computed without the
// 256-bit limit of sdkmath.Int (amount may be up to 2^256-1); the result is
// below amount, so it fits.
func (p FeeParams) proportionalFee(amount sdkmath.Int) sdkmath.Int {
	product := new(big.Int).Mul(amount.BigInt(), big.NewInt(int64(p.FeeBps)))
	return sdkmath.NewIntFromBigInt(product.Quo(product, big.NewInt(FeeBpsDenominator)))
}

// ID parses the escrow's request ID.
func (e OutboundFeeEscrow) ID() ([32]byte, error) {
	id, canonical, err := ParseRequestID(e.RequestId)
	if err != nil || canonical != e.RequestId {
		return [32]byte{}, errors.New("outbound fee escrow request ID must be 0x-prefixed lowercase hex")
	}
	return id, nil
}

// Validate checks a held commission: a positive amount, a canonical
// collector and a positive maturity.
func (e OutboundFeeEscrow) Validate() error {
	if _, err := e.ID(); err != nil {
		return err
	}
	if _, err := ParseAmount(e.Fee); err != nil {
		return errors.New("outbound fee escrow amount must be a canonical positive decimal integer")
	}
	collector, err := NormalizeFeeCollector(e.FeeCollector)
	if err != nil || collector == "" || collector != e.FeeCollector {
		return errors.New("outbound fee escrow collector must be a canonical bech32 account")
	}
	if e.MaturesUnix <= 0 {
		return errors.New("outbound fee escrow maturity must be positive")
	}
	return nil
}

// MaxOutboundGross is the largest amount a sender can pay so that the net
// amount does not exceed netCap ("0" when even the minimum amount does not
// fit). The net amount never decreases as the amount grows, so a binary
// search over [0, 2 * netCap + min_outbound_fee + 1] finds it.
func (p FeeParams) MaxOutboundGross(netCap sdkmath.Int) (sdkmath.Int, error) {
	if err := p.Validate(); err != nil {
		return sdkmath.Int{}, err
	}
	if !netCap.IsPositive() {
		return sdkmath.ZeroInt(), nil
	}
	minimum, err := p.MinOutboundFeeAmount()
	if err != nil {
		return sdkmath.Int{}, err
	}
	maxAmount := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	high := new(big.Int).Add(new(big.Int).Lsh(netCap.BigInt(), 1), minimum.BigInt())
	high.Add(high, big.NewInt(1))
	if high.Cmp(maxAmount) > 0 {
		high = maxAmount
	}
	low := big.NewInt(0) // net(low) <= netCap always holds
	for low.Cmp(high) < 0 {
		middle := new(big.Int).Add(low, high)
		middle.Add(middle, big.NewInt(1)).Rsh(middle, 1)
		quote, err := p.OutboundQuote(sdkmath.NewIntFromBigInt(middle))
		if err != nil {
			return sdkmath.Int{}, err
		}
		if quote.Net.LTE(netCap) {
			low = middle
		} else {
			high = middle.Sub(middle, big.NewInt(1))
		}
	}
	result := sdkmath.NewIntFromBigInt(low)
	if result.LT(minimum.AddRaw(1)) {
		return sdkmath.ZeroInt(), nil
	}
	return result, nil
}
