package ethsecp256k1

import (
	"math/big"
	"testing"

	gogoproto "github.com/cosmos/gogoproto/proto"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"

	"github.com/xitcoin-xtc/pos-chain/ethereum/eip712"

	"cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/codec/address"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptocodec "github.com/cosmos/cosmos-sdk/crypto/codec"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/crypto/types/multisig"
	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	txsigning "github.com/cosmos/cosmos-sdk/x/tx/signing"
)

var secp256k1N = crypto.S256().Params().N

func withV(sig []byte, v byte) []byte {
	out := append([]byte{}, sig[:64]...)
	return append(out, v)
}

// highS returns the other valid ECDSA signature of the same (R, S) pair:
// (R, N - S), with the opposite recovery ID when sig has a V byte.
func highS(sig []byte) []byte {
	s := new(big.Int).SetBytes(sig[32:64])
	s.Sub(secp256k1N, s)
	out := append([]byte{}, sig[:32]...)
	out = append(out, s.FillBytes(make([]byte, 32))...)
	if len(sig) == EIP712SignatureLength {
		out = append(out, sig[64]^1)
	}
	return out
}

// acceptedVs returns every V for which R || S || V verifies over msg.
func acceptedVs(pubKey *PubKey, msg, sig []byte) []int {
	var accepted []int
	for v := 0; v < 256; v++ {
		if pubKey.VerifySignature(msg, withV(sig, byte(v))) {
			accepted = append(accepted, v)
		}
	}
	return accepted
}

// directSignDoc returns SIGN_MODE_DIRECT sign bytes that the EIP-712 path can
// convert.
func directSignDoc(t *testing.T) []byte {
	t.Helper()
	registry, err := codectypes.NewInterfaceRegistryWithOptions(codectypes.InterfaceRegistryOptions{
		// Gogoproto and pulsar descriptors, as the application uses.
		ProtoFiles: gogoproto.HybridResolver,
		SigningOptions: txsigning.Options{
			AddressCodec:          address.NewBech32Codec(sdk.Bech32PrefixAccAddr),
			ValidatorAddressCodec: address.NewBech32Codec(sdk.Bech32PrefixValAddr),
		},
	})
	require.NoError(t, err)
	cryptocodec.RegisterInterfaces(registry)
	banktypes.RegisterInterfaces(registry)
	eip712.SetEncodingConfig(codec.NewLegacyAmino(), registry, 9000)

	signer := secp256k1.GenPrivKey().PubKey()
	addr := sdk.AccAddress(signer.Address())
	msgAny, err := codectypes.NewAnyWithValue(banktypes.NewMsgSend(addr, addr, sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, math.NewInt(1)))))
	require.NoError(t, err)
	bodyBz, err := (&txtypes.TxBody{Messages: []*codectypes.Any{msgAny}}).Marshal()
	require.NoError(t, err)
	pubKeyAny, err := codectypes.NewAnyWithValue(signer)
	require.NoError(t, err)
	authInfoBz, err := (&txtypes.AuthInfo{
		SignerInfos: []*txtypes.SignerInfo{{
			PublicKey: pubKeyAny,
			ModeInfo:  &txtypes.ModeInfo{Sum: &txtypes.ModeInfo_Single_{Single: &txtypes.ModeInfo_Single{Mode: signing.SignMode_SIGN_MODE_DIRECT}}},
		}},
		Fee: &txtypes.Fee{Amount: sdk.NewCoins(sdk.NewCoin(sdk.DefaultBondDenom, math.NewInt(1000))), GasLimit: 100000},
	}).Marshal()
	require.NoError(t, err)
	signDoc, err := (&txtypes.SignDoc{BodyBytes: bodyBz, AuthInfoBytes: authInfoBz, ChainId: "xitcoin-testnet-v2-1"}).Marshal()
	require.NoError(t, err)
	return signDoc
}

// eip712Signature signs the EIP-712 representation of signDoc as
// eth_signTypedData_v4 does: 65 bytes, V 27 or 28.
func eip712Signature(t *testing.T, privKey *PrivKey, signDoc []byte) []byte {
	t.Helper()
	eip712Bytes, err := eip712.GetEIP712BytesForMsg(signDoc)
	require.NoError(t, err)
	sig, err := privKey.SignRecoverable(eip712Bytes)
	require.NoError(t, err)
	sig[crypto.RecoveryIDOffset] += 27
	return sig
}

func TestVerifySignatureAcceptsOnlyRAndS(t *testing.T) {
	privKey, err := GenerateKey()
	require.NoError(t, err)
	pubKey := privKey.PubKey().(*PubKey)
	other, err := GenerateKey()
	require.NoError(t, err)

	msg := []byte("sign bytes of a cosmos transaction")
	sig, err := privKey.Sign(msg)
	require.NoError(t, err)
	require.Len(t, sig, SignatureLength)
	require.True(t, pubKey.VerifySignature(msg, sig), "keyring signature")

	recoverable, err := privKey.SignRecoverable(msg)
	require.NoError(t, err)
	require.Equal(t, sig, recoverable[:64])
	v := recoverable[crypto.RecoveryIDOffset]

	for name, encoding := range map[string][]byte{
		"with its recovery ID (the pre-upgrade keyring form)": recoverable,
		"with the other recovery ID":                          withV(sig, v^1),
		"with V + 27":                                         withV(sig, v+27),
		"with V 0xff":                                         withV(sig, 0xff),
		"high S":                                              highS(sig),
		"63 bytes":                                            sig[:63],
		"empty":                                               {},
		"nil":                                                 nil,
	} {
		require.False(t, pubKey.VerifySignature(msg, encoding), name)
	}

	require.Empty(t, acceptedVs(pubKey, msg, sig), "no 65-byte form of a sign-bytes signature verifies")
	require.False(t, pubKey.VerifySignature([]byte("other sign bytes"), sig), "other message")
	otherSig, err := other.Sign(msg)
	require.NoError(t, err)
	require.False(t, pubKey.VerifySignature(msg, otherSig), "other key")
}

func TestVerifySignatureUncompressedKey(t *testing.T) {
	// crypto.VerifySignature parses an uncompressed key: such a key keeps
	// verifying its canonical signatures.
	privKey, err := GenerateKey()
	require.NoError(t, err)
	key, err := privKey.ToECDSA()
	require.NoError(t, err)
	pubKey := &PubKey{Key: crypto.FromECDSAPub(&key.PublicKey)}
	msg := []byte("sign bytes")
	sig, err := privKey.Sign(msg)
	require.NoError(t, err)
	require.True(t, pubKey.VerifySignature(msg, sig))
	require.Empty(t, acceptedVs(pubKey, msg, sig))

	signDoc := directSignDoc(t)
	typed := eip712Signature(t, privKey, signDoc)
	require.True(t, pubKey.VerifySignature(signDoc, typed))
	require.Equal(t, []int{int(typed[64])}, acceptedVs(pubKey, signDoc, typed))
	require.False(t, (&PubKey{Key: []byte{4, 1, 2}}).VerifySignature(msg, sig), "malformed key")
}

func TestVerifySignatureManyKeys(t *testing.T) {
	// Both recovery IDs occur: whatever it is, only the 64-byte form verifies.
	seen := map[byte]bool{}
	for i := 0; i < 64; i++ {
		privKey, err := GenerateKey()
		require.NoError(t, err)
		pubKey := privKey.PubKey().(*PubKey)
		msg := []byte{byte(i), 'm', 's', 'g'}
		recoverable, err := privKey.SignRecoverable(msg)
		require.NoError(t, err)
		seen[recoverable[64]] = true
		require.True(t, pubKey.VerifySignature(msg, recoverable[:64]))
		require.False(t, pubKey.VerifySignature(msg, recoverable))
		require.False(t, pubKey.VerifySignature(msg, withV(recoverable, recoverable[64]^1)))
	}
	require.True(t, seen[0] && seen[1], "both recovery IDs exercised")
}

func TestVerifySignatureEIP712(t *testing.T) {
	privKey, err := GenerateKey()
	require.NoError(t, err)
	pubKey := privKey.PubKey().(*PubKey)
	signDoc := directSignDoc(t)

	// eth_signTypedData_v4 (MetaMask) and the Ledger Ethereum app return V 27
	// or 28: that form verifies against the sign bytes, with exactly one V.
	sig := eip712Signature(t, privKey, signDoc)
	v := sig[crypto.RecoveryIDOffset]
	require.Contains(t, []byte{27, 28}, v)
	require.True(t, pubKey.VerifySignature(signDoc, sig))
	require.Equal(t, []int{int(v)}, acceptedVs(pubKey, signDoc, sig), "exactly one V verifies")

	for name, encoding := range map[string][]byte{
		"V - 27":         withV(sig, v-27),
		"other V":        withV(sig, v^3), // 27 <-> 28
		"64-byte R || S": sig[:64],
		"high S":         highS(sig),
		"66 bytes":       append(append([]byte{}, sig...), 0),
	} {
		require.False(t, pubKey.VerifySignature(signDoc, encoding), name)
	}

	// The EIP-712 bytes themselves are a plain message: their 64-byte
	// signature verifies over them, the typed-data form does not.
	eip712Bytes, err := eip712.GetEIP712BytesForMsg(signDoc)
	require.NoError(t, err)
	require.True(t, pubKey.VerifySignature(eip712Bytes, sig[:64]))
	require.False(t, pubKey.VerifySignature(eip712Bytes, sig))

	// A keyring signature over the sign bytes is not an EIP-712 signature.
	direct, err := privKey.SignRecoverable(signDoc)
	require.NoError(t, err)
	require.True(t, pubKey.VerifySignature(signDoc, direct[:64]))
	require.False(t, pubKey.VerifySignature(signDoc, withV(direct, direct[64]+27)))
}

func TestRecoverableSignature(t *testing.T) {
	privKey, err := GenerateKey()
	require.NoError(t, err)
	pubKey := privKey.PubKey()
	digest := crypto.Keccak256([]byte("ethereum transaction hash"))
	expected, err := privKey.SignRecoverable(digest)
	require.NoError(t, err)

	sig, err := privKey.Sign(digest)
	require.NoError(t, err)
	got, err := RecoverableSignature(pubKey, digest, sig)
	require.NoError(t, err)
	require.Equal(t, expected, got)
	got, err = RecoverableSignature(pubKey, digest, expected)
	require.NoError(t, err)
	require.Equal(t, expected, got)
	require.Equal(t, digest, SigningDigest(digest))
	require.Equal(t, crypto.Keccak256([]byte("msg")), SigningDigest([]byte("msg")))

	other, err := GenerateKey()
	require.NoError(t, err)
	_, err = RecoverableSignature(other.PubKey(), digest, sig)
	require.Error(t, err)
	_, err = RecoverableSignature(pubKey, digest, withV(expected, expected[64]^1))
	require.Error(t, err)
	_, err = RecoverableSignature(pubKey, digest[:31], sig)
	require.Error(t, err)
	_, err = RecoverableSignature(secp256k1.GenPrivKey().PubKey(), digest, sig)
	require.Error(t, err)
}

func TestVerifyMultisignatureWithEthSecp256k1Members(t *testing.T) {
	keys := make([]*PrivKey, 3)
	pubKeys := make([]cryptotypes.PubKey, 3)
	for i := range keys {
		var err error
		keys[i], err = GenerateKey()
		require.NoError(t, err)
		pubKeys[i] = keys[i].PubKey()
	}
	multisigKey := kmultisig.NewLegacyAminoPubKey(2, pubKeys)
	signDoc := directSignDoc(t)
	signBytes := func(signing.SignMode) ([]byte, error) { return signDoc, nil }

	build := func(sigs map[int][]byte) *signing.MultiSignatureData {
		data := multisig.NewMultisig(len(pubKeys))
		for i := range pubKeys {
			if sig, ok := sigs[i]; ok {
				require.NoError(t, multisig.AddSignatureFromPubKey(data,
					&signing.SingleSignatureData{SignMode: signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON, Signature: sig},
					pubKeys[i], pubKeys))
			}
		}
		return data
	}

	keyringSig := func(i int) []byte {
		sig, err := keys[i].Sign(signDoc)
		require.NoError(t, err)
		return sig
	}

	// Keyring members (tx sign --multisig): 64 bytes.
	require.NoError(t, multisigKey.VerifyMultisignature(signBytes, build(map[int][]byte{0: keyringSig(0), 2: keyringSig(2)})))
	// A Ledger member signs the EIP-712 representation: 65 bytes, V 27 or 28.
	require.NoError(t, multisigKey.VerifyMultisignature(signBytes, build(map[int][]byte{0: keyringSig(0), 1: eip712Signature(t, keys[1], signDoc)})))

	// Re-encoding one member signature is rejected.
	recoverable, err := keys[2].SignRecoverable(signDoc)
	require.NoError(t, err)
	for name, encoding := range map[string][]byte{
		"member signature with V (pre-upgrade keyring form)": recoverable,
		"member signature with V + 27":                       withV(recoverable, recoverable[64]+27),
		"high-S member signature":                            highS(recoverable[:64]),
	} {
		require.Error(t, multisigKey.VerifyMultisignature(signBytes, build(map[int][]byte{0: keyringSig(0), 2: encoding})), name)
	}
}

func TestValidateSignatureEncoding(t *testing.T) {
	require.NoError(t, ValidateSignatureEncoding(make([]byte, 64)))
	sig := make([]byte, EIP712SignatureLength)
	for v := 0; v < 256; v++ {
		sig[64] = byte(v)
		err := ValidateSignatureEncoding(sig)
		if v == 27 || v == 28 {
			require.NoError(t, err, v)
		} else {
			require.ErrorContains(t, err, "a 65-byte eth_secp256k1 signature must be an EIP-712 signature with V 27 or 28", v)
		}
	}
	require.ErrorContains(t, ValidateSignatureEncoding(make([]byte, 63)), "must be 64 bytes (R || S), or 65 bytes (R || S || V) for an EIP-712 signature, got 63")
	require.ErrorContains(t, ValidateSignatureEncoding(nil), "got 0")
	require.ErrorContains(t, ValidateSignatureEncoding(make([]byte, 66)), "got 66")
}
