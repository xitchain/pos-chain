package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"strconv"
	"testing"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"

	abci "github.com/cometbft/cometbft/abci/types"

	"github.com/xitcoin-xtc/pos-chain/crypto/ethsecp256k1"
	"github.com/xitcoin-xtc/pos-chain/crypto/hd"
	evmkeyring "github.com/xitcoin-xtc/pos-chain/crypto/keyring"
	"github.com/xitcoin-xtc/pos-chain/ethereum/eip712"
	"github.com/xitcoin-xtc/pos-chain/testutil/integration/evm/grpc"
	"github.com/xitcoin-xtc/pos-chain/testutil/integration/evm/network"
	testkeyring "github.com/xitcoin-xtc/pos-chain/testutil/keyring"

	sdkmath "cosmossdk.io/math"

	"github.com/cosmos/cosmos-sdk/client"
	clienttx "github.com/cosmos/cosmos-sdk/client/tx"
	sdkkeyring "github.com/cosmos/cosmos-sdk/crypto/keyring"
	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/crypto/types/multisig"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

const signatureTestGas = 300_000

// signatureTestChain is a local chain whose prefunded accounts are the
// keyring keys and the extra addresses.
type signatureTestChain struct {
	nw      *network.UnitTestNetwork
	handler grpc.Handler
	keyring testkeyring.Keyring
}

func newSignatureTestChain(t *testing.T, keyring testkeyring.Keyring, extra ...sdk.AccAddress) signatureTestChain {
	t.Helper()
	nw := network.NewUnitTestNetwork(CreateEvmd, network.WithPreFundedAccounts(append(keyring.GetAllAccAddrs(), extra...)...))
	return signatureTestChain{nw: nw, handler: grpc.NewIntegrationHandler(nw), keyring: keyring}
}

// feeMargin pays twice the queried base fee: the base fee can rise by up to
// 1/8 per block (EIP-1559) between the query and CheckTx, and a fee exactly at
// the queried base fee then fails with "insufficient fee" before the
// signature is checked.
const feeMargin = 2

// unsignedSend returns a bank send from `from` with an empty signature of the
// given mode, and the signer data to sign it with.
func (c signatureTestChain) unsignedSend(t *testing.T, from sdk.AccAddress, pubKey cryptotypes.PubKey, mode signing.SignMode) (client.TxBuilder, authsigning.SignerData) {
	t.Helper()
	account, err := c.handler.GetAccount(from.String())
	require.NoError(t, err)
	baseFee, err := c.handler.GetBaseFee()
	require.NoError(t, err)

	builder := c.nw.GetEncodingConfig().TxConfig.NewTxBuilder()
	require.NoError(t, builder.SetMsgs(&banktypes.MsgSend{
		FromAddress: from.String(), ToAddress: c.keyring.GetAccAddr(0).String(),
		Amount: sdk.NewCoins(sdk.NewCoin(c.nw.GetBaseDenom(), sdkmath.NewInt(1000))),
	}))
	builder.SetGasLimit(signatureTestGas)
	builder.SetFeeAmount(sdk.NewCoins(sdk.NewCoin(c.nw.GetBaseDenom(), baseFee.BaseFee.MulInt64(signatureTestGas*feeMargin).Ceil().RoundInt())))

	var data signing.SignatureData = &signing.SingleSignatureData{SignMode: mode}
	if multisigKey, ok := pubKey.(*kmultisig.LegacyAminoPubKey); ok {
		data = multisig.NewMultisig(len(multisigKey.GetPubKeys()))
	}
	require.NoError(t, builder.SetSignatures(signing.SignatureV2{PubKey: pubKey, Data: data, Sequence: account.GetSequence()}))
	return builder, authsigning.SignerData{
		ChainID: c.nw.GetChainID(), AccountNumber: account.GetAccountNumber(), Sequence: account.GetSequence(),
		Address: from.String(), PubKey: pubKey,
	}
}

func (c signatureTestChain) signBytes(t *testing.T, builder client.TxBuilder, signerData authsigning.SignerData, mode signing.SignMode) []byte {
	t.Helper()
	bz, err := authsigning.GetSignBytesAdapter(context.Background(), c.nw.GetEncodingConfig().TxConfig.SignModeHandler(), mode, signerData, builder.GetTx())
	require.NoError(t, err)
	return bz
}

func (c signatureTestChain) encode(t *testing.T, builder client.TxBuilder) []byte {
	t.Helper()
	bz, err := c.nw.GetEncodingConfig().TxConfig.TxEncoder()(builder.GetTx())
	require.NoError(t, err)
	return bz
}

// keyringSignature signs as the keyring (`xitcoind tx sign`) does: 64 bytes
// R || S.
func keyringSignature(t *testing.T, privKey cryptotypes.PrivKey, signBytes []byte) []byte {
	t.Helper()
	sig, err := privKey.Sign(signBytes)
	require.NoError(t, err)
	require.Len(t, sig, ethsecp256k1.SignatureLength)
	return sig
}

// recoverableSignature is the 65-byte R || S || V form (V 0 or 1) that the
// keyring produced before xitcoin-security-hardening-v2.
func recoverableSignature(t *testing.T, privKey cryptotypes.PrivKey, signBytes []byte) []byte {
	t.Helper()
	ethPrivKey, ok := privKey.(*ethsecp256k1.PrivKey)
	require.True(t, ok)
	sig, err := ethPrivKey.SignRecoverable(signBytes)
	require.NoError(t, err)
	return sig
}

// typedDataSignature signs the EIP-712 representation of the sign bytes as
// eth_signTypedData_v4 (MetaMask) and the Ledger Ethereum app do: 65 bytes,
// V 27 or 28.
func typedDataSignature(t *testing.T, privKey cryptotypes.PrivKey, signBytes []byte) []byte {
	t.Helper()
	eip712Bytes, err := eip712.GetEIP712BytesForMsg(signBytes)
	require.NoError(t, err)
	sig := recoverableSignature(t, privKey, eip712Bytes)
	sig[crypto.RecoveryIDOffset] += 27
	return sig
}

// highS returns (R, N - S): the other valid ECDSA signature of the pair.
func highS(sig []byte) []byte {
	s := new(big.Int).SetBytes(sig[32:64])
	s.Sub(crypto.S256().Params().N, s)
	return append(append([]byte{}, sig[:32]...), s.FillBytes(make([]byte, 32))...)
}

func setSingleSignature(t *testing.T, builder client.TxBuilder, signerData authsigning.SignerData, mode signing.SignMode, sig []byte) {
	t.Helper()
	require.NoError(t, builder.SetSignatures(signing.SignatureV2{
		PubKey: signerData.PubKey, Data: &signing.SingleSignatureData{SignMode: mode, Signature: sig}, Sequence: signerData.Sequence,
	}))
}

// withSignature re-wraps the signed transaction bytes with another
// signature, which is what anyone holding the broadcast transaction can do.
func withSignature(t *testing.T, txBytes, sig []byte) []byte {
	t.Helper()
	var raw txtypes.TxRaw
	require.NoError(t, raw.Unmarshal(txBytes))
	raw.Signatures = [][]byte{sig}
	bz, err := raw.Marshal()
	require.NoError(t, err)
	return bz
}

func withV(sig []byte, v byte) []byte {
	return append(append([]byte{}, sig[:64]...), v)
}

func requireLands(t *testing.T, c signatureTestChain, txBytes []byte) {
	t.Helper()
	res, err := c.nw.CheckTx(txBytes)
	require.NoError(t, err)
	require.Zero(t, res.Code, res.Log)
	block, err := c.nw.NextBlockWithTxs(txBytes)
	require.NoError(t, err)
	require.Len(t, block.TxResults, 1)
	require.Zero(t, block.TxResults[0].Code, block.TxResults[0].Log)
}

func requireUnauthorized(t *testing.T, res *abci.ResponseCheckTx, contains string) {
	t.Helper()
	require.Equal(t, sdkerrors.ErrUnauthorized.ABCICode(), res.Code, res.Log)
	require.Equal(t, sdkerrors.ErrUnauthorized.Codespace(), res.Codespace)
	require.Contains(t, res.Log, contains)
}

// TestReencodedSignatureCannotReplaceTheSignedTransaction reproduces the
// signature malleability of eth_secp256k1 Cosmos transactions and checks the
// fix: before it, every copy below that keeps R and S and appends a V byte
// (any V) passed CheckTx on a node that had not seen the original, and the
// first one included in a block executed in place of the original (with
// another transaction hash, paid by the signer) while the original failed
// with an account sequence mismatch.
func TestReencodedSignatureCannotReplaceTheSignedTransaction(t *testing.T) {
	keyring := testkeyring.New(2)
	chain := newSignatureTestChain(t, keyring)
	sender := keyring.GetKey(1)

	builder, signerData := chain.unsignedSend(t, sender.AccAddr, sender.Priv.PubKey(), signing.SignMode_SIGN_MODE_DIRECT)
	signBytes := chain.signBytes(t, builder, signerData, signing.SignMode_SIGN_MODE_DIRECT)
	sig := keyringSignature(t, sender.Priv, signBytes)
	setSingleSignature(t, builder, signerData, signing.SignMode_SIGN_MODE_DIRECT, sig)
	signed := chain.encode(t, builder)
	recoverable := recoverableSignature(t, sender.Priv, signBytes)
	require.Equal(t, sig, recoverable[:64])
	v := recoverable[crypto.RecoveryIDOffset]

	reencoded := []struct {
		name string
		sig  []byte
		log  string
	}{
		{"R || S || V (the pre-upgrade keyring form)", recoverable, "a 65-byte eth_secp256k1 signature must be an EIP-712 signature with V 27 or 28, got V " + strconv.Itoa(int(v))},
		{"other recovery ID appended", withV(sig, v^1), "must be an EIP-712 signature with V 27 or 28"},
		{"V + 27 appended", withV(sig, v+27), "signature verification failed"},
		{"V 0xff appended", withV(sig, 0xff), "got V 255"},
		{"high S", highS(sig), "signature verification failed"},
		{"63 bytes", sig[:63], "eth_secp256k1 signature must be 64 bytes (R || S), or 65 bytes (R || S || V) for an EIP-712 signature, got 63"},
		{"66 bytes", append(append([]byte{}, recoverable...), v), "got 66"},
	}

	// Every node rejects every re-encoding; each check runs on a fresh node
	// that has not seen the signed transaction.
	for _, tc := range reencoded {
		node := newSignatureTestChain(t, keyring)
		res, err := node.nw.CheckTx(withSignature(t, signed, tc.sig))
		require.NoError(t, err)
		requireUnauthorized(t, res, tc.log)
	}
	res, err := chain.nw.CheckTx(signed)
	require.NoError(t, err)
	require.Zero(t, res.Code, res.Log)

	// A proposer including a re-encoding first cannot displace the signed
	// transaction: the copy fails and the original executes.
	before, err := chain.handler.GetBalanceFromBank(sender.AccAddr, chain.nw.GetBaseDenom())
	require.NoError(t, err)
	txs := make([][]byte, 0, len(reencoded)+1)
	for _, tc := range reencoded {
		txs = append(txs, withSignature(t, signed, tc.sig))
	}
	txs = append(txs, signed)
	block, err := chain.nw.NextBlockWithTxs(txs...)
	require.NoError(t, err)
	require.Len(t, block.TxResults, len(txs))
	for i, tc := range reencoded {
		require.Equal(t, sdkerrors.ErrUnauthorized.ABCICode(), block.TxResults[i].Code, tc.name)
		require.NotEqual(t, sha256.Sum256(txs[i]), sha256.Sum256(signed), tc.name)
	}
	landed := block.TxResults[len(txs)-1]
	require.Zero(t, landed.Code, landed.Log)

	after, err := chain.handler.GetBalanceFromBank(sender.AccAddr, chain.nw.GetBaseDenom())
	require.NoError(t, err)
	fee := builder.GetTx().GetFee().AmountOf(chain.nw.GetBaseDenom())
	require.Equal(t, before.Balance.Amount.Sub(fee).SubRaw(1000), after.Balance.Amount, "charged once: the original's fee and amount")
	account, err := chain.handler.GetAccount(sender.AccAddr.String())
	require.NoError(t, err)
	require.Equal(t, signerData.Sequence+1, account.GetSequence())
}

// TestKeyringSignaturesStillLand signs through the Cosmos SDK keyring and
// client.tx.Sign, the path of every xitcoind tx command, tx sign and gentx, in
// both sign modes: the keyring now produces 64 bytes R || S, and the
// transaction lands.
func TestKeyringSignaturesStillLand(t *testing.T) {
	keyring := testkeyring.New(2)
	chain := newSignatureTestChain(t, keyring)
	sender := keyring.GetKey(1)
	encodingConfig := chain.nw.GetEncodingConfig()

	kr, err := sdkkeyring.New("xitcoind", sdkkeyring.BackendMemory, t.TempDir(), nil, encodingConfig.Codec, evmkeyring.Option())
	require.NoError(t, err)
	require.NoError(t, kr.ImportPrivKeyHex("sender", hex.EncodeToString(sender.Priv.Bytes()), string(hd.EthSecp256k1Type)))

	for _, mode := range []signing.SignMode{signing.SignMode_SIGN_MODE_DIRECT, signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON} {
		builder, signerData := chain.unsignedSend(t, sender.AccAddr, sender.Priv.PubKey(), mode)
		txf := clienttx.Factory{}.
			WithKeybase(kr).WithTxConfig(encodingConfig.TxConfig).WithChainID(signerData.ChainID).
			WithAccountNumber(signerData.AccountNumber).WithSequence(signerData.Sequence).WithSignMode(mode)
		require.NoError(t, clienttx.Sign(context.Background(), txf, "sender", builder, true))

		sigs, err := builder.GetTx().GetSignaturesV2()
		require.NoError(t, err)
		require.Len(t, sigs, 1)
		single, ok := sigs[0].Data.(*signing.SingleSignatureData)
		require.True(t, ok)
		require.Len(t, single.Signature, ethsecp256k1.SignatureLength, mode.String())
		requireLands(t, chain, chain.encode(t, builder))
	}
}

// TestEIP712SignaturesStillLand covers the eth_signTypedData_v4 (MetaMask)
// and Ledger path: the signature over the EIP-712 representation of the sign
// bytes, with V 27 or 28, verifies through the eth_secp256k1 key; the same
// signature with V 0 or 1, or without V, is another encoding and is rejected.
func TestEIP712SignaturesStillLand(t *testing.T) {
	keyring := testkeyring.New(2)
	chain := newSignatureTestChain(t, keyring)
	sender := keyring.GetKey(1)
	for _, mode := range []signing.SignMode{signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON, signing.SignMode_SIGN_MODE_DIRECT} {
		builder, signerData := chain.unsignedSend(t, sender.AccAddr, sender.Priv.PubKey(), mode)
		sig := typedDataSignature(t, sender.Priv, chain.signBytes(t, builder, signerData, mode))
		setSingleSignature(t, builder, signerData, mode, sig)
		signed := chain.encode(t, builder)

		v := sig[crypto.RecoveryIDOffset]
		for name, other := range map[string][]byte{
			"V - 27":  withV(sig, v-27),
			"other V": withV(sig, v^3),
			"64-byte": sig[:64],
		} {
			res, err := chain.nw.CheckTx(withSignature(t, signed, other))
			require.NoError(t, err)
			require.Equal(t, sdkerrors.ErrUnauthorized.ABCICode(), res.Code, "%s %s: %s", mode, name, res.Log)
		}
		requireLands(t, chain, signed)
	}
}

// TestEthSecp256k1MultisigStillLands covers a 2-of-3 LegacyAminoPubKey with
// eth_secp256k1 members, like the testnet administrative multisig: members
// signing with the keyring (`tx sign --multisig`, 64 bytes) or with a Ledger
// (EIP-712, 65 bytes) verify; a re-encoded member signature does not.
func TestEthSecp256k1MultisigStillLands(t *testing.T) {
	keyring := testkeyring.New(4)
	members := []cryptotypes.PrivKey{keyring.GetPrivKey(1), keyring.GetPrivKey(2), keyring.GetPrivKey(3)}
	memberPubKeys := make([]cryptotypes.PubKey, len(members))
	for i, member := range members {
		memberPubKeys[i] = member.PubKey()
	}
	multisigKey := kmultisig.NewLegacyAminoPubKey(2, memberPubKeys)
	multisigAddr := sdk.AccAddress(multisigKey.Address())
	chain := newSignatureTestChain(t, keyring, multisigAddr)
	mode := signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON

	build := func(sign map[int]func(cryptotypes.PrivKey, []byte) []byte) []byte {
		builder, signerData := chain.unsignedSend(t, multisigAddr, multisigKey, mode)
		signBytes := chain.signBytes(t, builder, signerData, mode)
		data := multisig.NewMultisig(len(members))
		for i := range members {
			signer, ok := sign[i]
			if !ok {
				continue
			}
			sig := &signing.SingleSignatureData{SignMode: mode, Signature: signer(members[i], signBytes)}
			require.NoError(t, multisig.AddSignatureFromPubKey(data, sig, memberPubKeys[i], memberPubKeys))
		}
		require.NoError(t, builder.SetSignatures(signing.SignatureV2{PubKey: multisigKey, Data: data, Sequence: signerData.Sequence}))
		return chain.encode(t, builder)
	}
	keyringMember := func(priv cryptotypes.PrivKey, bz []byte) []byte { return keyringSignature(t, priv, bz) }
	ledgerMember := func(priv cryptotypes.PrivKey, bz []byte) []byte { return typedDataSignature(t, priv, bz) }

	// Two keyring members.
	signed := build(map[int]func(cryptotypes.PrivKey, []byte) []byte{0: keyringMember, 2: keyringMember})
	requireLands(t, chain, signed)

	// A keyring member and a Ledger member.
	signed = build(map[int]func(cryptotypes.PrivKey, []byte) []byte{0: keyringMember, 1: ledgerMember})
	requireLands(t, chain, signed)

	// A member signature with V appended (the pre-upgrade keyring form) or
	// with a high S is rejected.
	for name, reencode := range map[string]func(cryptotypes.PrivKey, []byte) []byte{
		"member signature with V": func(priv cryptotypes.PrivKey, bz []byte) []byte { return recoverableSignature(t, priv, bz) },
		"high-S member signature": func(priv cryptotypes.PrivKey, bz []byte) []byte { return highS(keyringSignature(t, priv, bz)) },
	} {
		bad := build(map[int]func(cryptotypes.PrivKey, []byte) []byte{0: keyringMember, 2: reencode})
		res, err := chain.nw.CheckTx(bad)
		require.NoError(t, err)
		require.Equal(t, sdkerrors.ErrUnauthorized.ABCICode(), res.Code, "%s: %s", name, res.Log)
	}

	// Amino-JSON signatures do not cover the auth info, which carries the bit
	// array and the mode of each member signature. The SDK ignores signatures
	// past the marked members, bit array padding and non-minimal length
	// prefixes in the MultiSignature: a third party could re-encode a signed
	// multisig transaction in these ways. Each copy is rejected (a rejected
	// transaction leaves the check state unchanged), and the original lands.
	signed = build(map[int]func(cryptotypes.PrivKey, []byte) []byte{0: keyringMember, 2: keyringMember})
	var raw txtypes.TxRaw
	require.NoError(t, raw.Unmarshal(signed))
	var multiSignature cryptotypes.MultiSignature
	require.NoError(t, multiSignature.Unmarshal(raw.Signatures[0]))
	reencode := func(changeAuthInfo func(*txtypes.ModeInfo_Multi), signature []byte) []byte {
		var authInfo txtypes.AuthInfo
		require.NoError(t, authInfo.Unmarshal(raw.AuthInfoBytes))
		if changeAuthInfo != nil {
			changeAuthInfo(authInfo.SignerInfos[0].ModeInfo.GetMulti())
		}
		authInfoBytes, err := authInfo.Marshal()
		require.NoError(t, err)
		copied := txtypes.TxRaw{BodyBytes: raw.BodyBytes, AuthInfoBytes: authInfoBytes, Signatures: [][]byte{signature}}
		bz, err := copied.Marshal()
		require.NoError(t, err)
		return bz
	}
	trailing := cryptotypes.MultiSignature{Signatures: append(append([][]byte{}, multiSignature.Signatures...), make([]byte, 64))}
	trailingBytes, err := trailing.Marshal()
	require.NoError(t, err)
	// Field 1 with a two-byte length prefix for a 64-byte member signature.
	var nonMinimal []byte
	for _, member := range multiSignature.Signatures {
		require.Len(t, member, ethsecp256k1.SignatureLength)
		nonMinimal = append(append(nonMinimal, 0x0a, ethsecp256k1.SignatureLength|0x80, 0x00), member...)
	}
	want := map[string]string{
		"unselected trailing signature":              "multisig carries 3 signatures for 2 members marked in its bit array",
		"bit array padding bit":                      "multisig bit array has a bit set past its last member",
		"non-minimal MultiSignature length prefixes": "multisig signature is not canonically encoded",
	}
	for name, copied := range map[string][]byte{
		"unselected trailing signature": reencode(func(multi *txtypes.ModeInfo_Multi) {
			multi.ModeInfos = append(multi.ModeInfos, multi.ModeInfos[0])
		}, trailingBytes),
		"bit array padding bit": reencode(func(multi *txtypes.ModeInfo_Multi) {
			multi.Bitarray.Elems[0] |= 0x01
		}, raw.Signatures[0]),
		"non-minimal MultiSignature length prefixes": reencode(nil, nonMinimal),
	} {
		require.NotEqual(t, signed, copied, name)
		res, err := chain.nw.CheckTx(copied)
		require.NoError(t, err)
		requireUnauthorized(t, res, want[name])
	}
	requireLands(t, chain, signed)
}

// TestSignatureLengthOfTheKeyring pins the encodings the node produces,
// which every client must match: 64 bytes for a Cosmos transaction, and the
// 65-byte recoverable form for Ethereum signatures.
func TestSignatureLengthOfTheKeyring(t *testing.T) {
	key, err := ethsecp256k1.GenerateKey()
	require.NoError(t, err)
	sig, err := key.Sign([]byte("sign bytes"))
	require.NoError(t, err)
	require.Len(t, sig, ethsecp256k1.SignatureLength)
	require.NoError(t, ethsecp256k1.ValidateSignatureEncoding(sig))
	recoverable, err := key.SignRecoverable([]byte("sign bytes"))
	require.NoError(t, err)
	require.Len(t, recoverable, ethsecp256k1.EIP712SignatureLength)
	require.Equal(t, sig, recoverable[:64])
}

// TestSimulationConsumesTheGasOfExecution checks that simulating a
// transaction consumes the gas that executing it does, for every signing
// path, so that a gas limit taken from a simulation (`--gas auto`,
// adjustment 1.0) does not run out of gas in the block. Each case runs on a
// fresh chain: a simulation reads the committed state, so the fees that the
// previous block left in the fee collector (moved out at the start of the
// next block) would make it read a few bytes more than the execution.
func TestSimulationConsumesTheGasOfExecution(t *testing.T) {
	keyring := testkeyring.New(4)
	members := []cryptotypes.PrivKey{keyring.GetPrivKey(1), keyring.GetPrivKey(2), keyring.GetPrivKey(3)}
	memberPubKeys := make([]cryptotypes.PubKey, len(members))
	for i, member := range members {
		memberPubKeys[i] = member.PubKey()
	}
	multisigKey := kmultisig.NewLegacyAminoPubKey(2, memberPubKeys)
	multisigAddr := sdk.AccAddress(multisigKey.Address())
	sender := keyring.GetKey(1)

	simulate := func(chain signatureTestChain, bz []byte) uint64 {
		t.Helper()
		res, err := chain.nw.Simulate(bz)
		require.NoError(t, err)
		return res.GasInfo.GasUsed
	}
	deliver := func(chain signatureTestChain, bz []byte) (uint32, uint64, string) {
		t.Helper()
		block, err := chain.nw.NextBlockWithTxs(bz)
		require.NoError(t, err)
		require.Len(t, block.TxResults, 1)
		return block.TxResults[0].Code, uint64(block.TxResults[0].GasUsed), block.TxResults[0].Log //nolint:gosec // gas used is not negative
	}
	setGas := func(chain signatureTestChain, builder client.TxBuilder, gas uint64) {
		baseFee, err := chain.handler.GetBaseFee()
		require.NoError(t, err)
		builder.SetGasLimit(gas)
		builder.SetFeeAmount(sdk.NewCoins(sdk.NewCoin(chain.nw.GetBaseDenom(), baseFee.BaseFee.MulInt64(int64(gas)*feeMargin).Ceil().RoundInt()))) //nolint:gosec // test gas fits int64
	}

	for _, tc := range []struct {
		name string
		mode signing.SignMode
		sign func(cryptotypes.PrivKey, []byte) []byte
	}{
		{"direct", signing.SignMode_SIGN_MODE_DIRECT, func(p cryptotypes.PrivKey, bz []byte) []byte { return keyringSignature(t, p, bz) }},
		{"amino-JSON", signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON, func(p cryptotypes.PrivKey, bz []byte) []byte { return keyringSignature(t, p, bz) }},
		{"EIP-712", signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON, func(p cryptotypes.PrivKey, bz []byte) []byte { return typedDataSignature(t, p, bz) }},
	} {
		chain := newSignatureTestChain(t, keyring)
		// As `--gas auto` does: simulate with an empty signature, use the
		// simulated gas as the limit, then sign.
		builder, signerData := chain.unsignedSend(t, sender.AccAddr, sender.Priv.PubKey(), tc.mode)
		estimate := simulate(chain, chain.encode(t, builder))
		setGas(chain, builder, estimate)
		setSingleSignature(t, builder, signerData, tc.mode, tc.sign(sender.Priv, chain.signBytes(t, builder, signerData, tc.mode)))
		signed := chain.encode(t, builder)

		// The signed transaction simulates to exactly the gas it executes with.
		simulated := simulate(chain, signed)
		code, used, log := deliver(chain, signed)
		require.Zero(t, code, "%s: %s", tc.name, log)
		require.Equal(t, simulated, used, tc.name)
		require.LessOrEqual(t, used, estimate, tc.name)
	}

	// A 2-of-3 multisig: `tx multisign` sets the gas limit, so only the signed
	// transaction is simulated.
	chain := newSignatureTestChain(t, keyring, multisigAddr)
	mode := signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON
	builder, signerData := chain.unsignedSend(t, multisigAddr, multisigKey, mode)
	signBytes := chain.signBytes(t, builder, signerData, mode)
	data := multisig.NewMultisig(len(members))
	for _, i := range []int{0, 2} {
		sig := &signing.SingleSignatureData{SignMode: mode, Signature: keyringSignature(t, members[i], signBytes)}
		require.NoError(t, multisig.AddSignatureFromPubKey(data, sig, memberPubKeys[i], memberPubKeys))
	}
	require.NoError(t, builder.SetSignatures(signing.SignatureV2{PubKey: multisigKey, Data: data, Sequence: signerData.Sequence}))
	signed := chain.encode(t, builder)
	simulated := simulate(chain, signed)
	code, used, log := deliver(chain, signed)
	require.Zero(t, code, log)
	require.Equal(t, simulated, used, "multisig")
}
