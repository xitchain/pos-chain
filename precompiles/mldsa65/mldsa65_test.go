package mldsa65_test

import (
	"bytes"
	"crypto/rand"
	"testing"

	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	precompile "github.com/xitcoin-xtc/pos-chain/precompiles/mldsa65"
	evmtypes "github.com/xitcoin-xtc/pos-chain/x/vm/types"

	sdkmldsa65 "github.com/cosmos/cosmos-sdk/crypto/keys/mldsa65"
)

var (
	one  = common.LeftPadBytes([]byte{1}, 32)
	zero = make([]byte, 32)
)

func input(pk, sig, msg []byte) []byte {
	return append(append(append([]byte{}, pk...), sig...), msg...)
}

func newKey(t *testing.T) (*mldsa65.PublicKey, *mldsa65.PrivateKey) {
	t.Helper()
	pk, sk, err := mldsa65.GenerateKey(rand.Reader)
	require.NoError(t, err)
	return pk, sk
}

func sign(t *testing.T, sk *mldsa65.PrivateKey, msg []byte) []byte {
	t.Helper()
	sig := make([]byte, mldsa65.SignatureSize)
	require.NoError(t, mldsa65.SignTo(sk, msg, nil, true, sig))
	return sig
}

func TestAddressAndName(t *testing.T) {
	p := precompile.Precompile{}
	require.Equal(t, common.HexToAddress("0x0000000000000000000000000000000000000900"), p.Address())
	require.Equal(t, "mldsa65", p.Name())
	require.Contains(t, evmtypes.AvailableStaticPrecompiles, evmtypes.MLDSA65PrecompileAddress)
}

func TestVerify(t *testing.T) {
	pk, sk := newKey(t)
	pkBytes, err := pk.MarshalBinary()
	require.NoError(t, err)

	msg := []byte("transfer 10 XTC to xtc1...")
	sig := sign(t, sk, msg)

	otherPk, _ := newKey(t)
	otherPkBytes, err := otherPk.MarshalBinary()
	require.NoError(t, err)

	tampered := bytes.Clone(sig)
	tampered[100] ^= 0x01

	emptySig := sign(t, sk, nil)

	// A signature made with a non-empty FIPS 204 context is not accepted:
	// the precompile uses the empty context, like Cosmos and CometBFT keys.
	ctxSig := make([]byte, mldsa65.SignatureSize)
	require.NoError(t, mldsa65.SignTo(sk, msg, []byte("ctx"), true, ctxSig))

	badPk := bytes.Repeat([]byte{0xff}, mldsa65.PublicKeySize)

	cases := []struct {
		name  string
		input []byte
		want  []byte
	}{
		{"valid signature", input(pkBytes, sig, msg), one},
		{"valid signature over an empty message", input(pkBytes, emptySig, nil), one},
		{"other message", input(pkBytes, sig, []byte("transfer 11 XTC to xtc1...")), zero},
		{"other public key", input(otherPkBytes, sig, msg), zero},
		{"tampered signature", input(pkBytes, tampered, msg), zero},
		{"non-empty context", input(pkBytes, ctxSig, msg), zero},
		{"malformed public key", input(badPk, sig, msg), zero},
		{"empty input", nil, zero},
		{"input one byte too short", input(pkBytes, sig[:len(sig)-1], nil), zero},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, precompile.Verify(tc.input))
		})
	}
}

// The precompile verifies the keys and signatures of Cosmos SDK ml_dsa_65
// accounts.
func TestVerifyCosmosAccountSignature(t *testing.T) {
	priv, err := sdkmldsa65.GenPrivKey()
	require.NoError(t, err)
	msg := []byte("sign bytes")
	sig, err := priv.Sign(msg)
	require.NoError(t, err)

	require.Equal(t, one, precompile.Verify(input(priv.PubKey().Bytes(), sig, msg)))
}

func TestRequiredGas(t *testing.T) {
	p := precompile.Precompile{}
	base := precompile.VerifyBaseGas
	word := precompile.VerifyPerWordGas
	n := precompile.MinInputLength

	require.Equal(t, uint64(13500), base)
	require.Equal(t, uint64(8), word)
	require.Equal(t, base, p.RequiredGas(nil))
	require.Equal(t, base, p.RequiredGas(make([]byte, n)))
	require.Equal(t, base+word, p.RequiredGas(make([]byte, n+1)))
	require.Equal(t, base+word, p.RequiredGas(make([]byte, n+32)))
	require.Equal(t, base+2*word, p.RequiredGas(make([]byte, n+33)))
	require.Equal(t, base+32*word, p.RequiredGas(make([]byte, n+1024)))
}

func BenchmarkVerify(b *testing.B) {
	pk, sk, err := mldsa65.GenerateKey(rand.Reader)
	require.NoError(b, err)
	pkBytes, err := pk.MarshalBinary()
	require.NoError(b, err)
	msg := bytes.Repeat([]byte{0x42}, 32)
	sig := make([]byte, mldsa65.SignatureSize)
	require.NoError(b, mldsa65.SignTo(sk, msg, nil, true, sig))
	in := input(pkBytes, sig, msg)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !bytes.Equal(precompile.Verify(in), one) {
			b.Fatal("invalid")
		}
	}
}
