// Package mldsa65 implements a stateless EVM precompile that verifies
// ML-DSA-65 signatures (NIST FIPS 204, security category 3).
//
// It verifies the same keys and signatures as Cosmos SDK v0.55 ml_dsa_65
// accounts and CometBFT ml_dsa_65 validator keys: the "pure" ML-DSA variant
// with an empty context string. It lets a smart contract (for example a
// smart-contract wallet) accept post-quantum signatures. It does not change
// how Ethereum externally owned accounts (0x… addresses) sign transactions:
// those remain secp256k1 (ECDSA).
//
// The interface follows the style of EIP-8051 (raw input, 32-byte result,
// no revert on a bad signature). EIP-8051 itself (a draft) only specifies
// ML-DSA-44 with an expanded public key, which is not the key format used
// by Cosmos accounts, so its addresses and input layout are not used here.
package mldsa65

import (
	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"

	evmtypes "github.com/xitcoin-xtc/pos-chain/x/vm/types"
)

var _ vm.PrecompiledContract = &Precompile{}

const (
	// PublicKeySize is the FIPS 204 encoded ML-DSA-65 public key size.
	PublicKeySize = mldsa65.PublicKeySize // 1952
	// SignatureSize is the FIPS 204 encoded ML-DSA-65 signature size.
	SignatureSize = mldsa65.SignatureSize // 3309
	// MinInputLength is the length of an input with an empty message.
	MinInputLength = PublicKeySize + SignatureSize

	// VerifyBaseGas is the fixed cost of one verification.
	VerifyBaseGas uint64 = 13500
	// VerifyPerWordGas is charged per 32-byte word of the message, which is
	// hashed with SHAKE256.
	VerifyPerWordGas uint64 = 8
)

var (
	valid   = common.LeftPadBytes([]byte{1}, 32)
	invalid = make([]byte, 32)
)

// Precompile verifies ML-DSA-65 signatures.
type Precompile struct{}

// Name returns the precompile name.
func (Precompile) Name() string { return "mldsa65" }

// Address returns the precompile address.
func (Precompile) Address() common.Address {
	return common.HexToAddress(evmtypes.MLDSA65PrecompileAddress)
}

// RequiredGas returns VerifyBaseGas plus VerifyPerWordGas per 32-byte word of
// the message.
func (Precompile) RequiredGas(input []byte) uint64 {
	var msgLen uint64
	if len(input) > MinInputLength {
		msgLen = uint64(len(input) - MinInputLength) //nolint:gosec // positive int, fits in uint64
	}
	return VerifyBaseGas + VerifyPerWordGas*((msgLen+31)/32)
}

// Run verifies a signature.
//
// Input: public key (1952 bytes) || signature (3309 bytes) || message (any
// length, possibly empty), with the FIPS 204 encodings and an empty context.
//
// Output: 32 bytes, 1 if the signature is valid, 0 otherwise (also for an
// input shorter than 5261 bytes or a malformed public key). It never reverts.
func (Precompile) Run(_ *vm.EVM, contract *vm.Contract, _ bool) ([]byte, error) {
	return Verify(contract.Input), nil
}

// Verify implements Run on a raw input.
func Verify(input []byte) []byte {
	if len(input) < MinInputLength {
		return invalid
	}
	var pk mldsa65.PublicKey
	if err := pk.UnmarshalBinary(input[:PublicKeySize]); err != nil {
		return invalid
	}
	sig := input[PublicKeySize:MinInputLength]
	msg := input[MinInputLength:]
	if !mldsa65.Verify(&pk, msg, nil, sig) {
		return invalid
	}
	return valid
}
