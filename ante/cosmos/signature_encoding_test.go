package cosmos_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/xitcoin-xtc/pos-chain/ante/cosmos"
	anteinterfaces "github.com/xitcoin-xtc/pos-chain/ante/interfaces"
	"github.com/xitcoin-xtc/pos-chain/crypto/ethsecp256k1"
	"github.com/xitcoin-xtc/pos-chain/encoding"
	"github.com/xitcoin-xtc/pos-chain/testutil/constants"

	"cosmossdk.io/math"

	kmultisig "github.com/cosmos/cosmos-sdk/crypto/keys/multisig"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/crypto/types/multisig"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// ethSig returns a 64-byte R || S signature.
func ethSig() []byte {
	sig := make([]byte, ethsecp256k1.SignatureLength)
	sig[0] = 1
	return sig
}

// eip712Sig returns a 65-byte R || S || V signature.
func eip712Sig(v byte) []byte {
	return append(ethSig(), v)
}

func single(sig []byte) *signing.SingleSignatureData {
	return &signing.SingleSignatureData{SignMode: signing.SignMode_SIGN_MODE_DIRECT, Signature: sig}
}

func ethPubKey(t *testing.T) cryptotypes.PubKey {
	t.Helper()
	key, err := ethsecp256k1.GenerateKey()
	require.NoError(t, err)
	return key.PubKey()
}

// multiSig builds the signature data of members whose index is in sigs.
func multiSig(t *testing.T, members []cryptotypes.PubKey, sigs map[int]signing.SignatureData) *signing.MultiSignatureData {
	t.Helper()
	data := multisig.NewMultisig(len(members))
	for i := range members {
		if sig, ok := sigs[i]; ok {
			require.NoError(t, multisig.AddSignatureFromPubKey(data, sig, members[i], members))
		}
	}
	return data
}

func TestCheckSignatureEncoding(t *testing.T) {
	ethKey := ethPubKey(t)
	cosmosKey := secp256k1.GenPrivKey().PubKey()
	members := []cryptotypes.PubKey{ethPubKey(t), ethPubKey(t), cosmosKey}
	multisigKey := kmultisig.NewLegacyAminoPubKey(2, members)
	nestedMembers := []cryptotypes.PubKey{multisigKey, ethPubKey(t)}
	nestedKey := kmultisig.NewLegacyAminoPubKey(1, nestedMembers)

	testCases := []struct {
		name   string
		pubKey cryptotypes.PubKey
		data   signing.SignatureData
		errMsg string
	}{
		{"64-byte R || S", ethKey, single(ethSig()), ""},
		{"EIP-712, V 27", ethKey, single(eip712Sig(27)), ""},
		{"EIP-712, V 28", ethKey, single(eip712Sig(28)), ""},
		{"65 bytes, V 0 (pre-upgrade keyring form)", ethKey, single(eip712Sig(0)), "a 65-byte eth_secp256k1 signature must be an EIP-712 signature with V 27 or 28, got V 0"},
		{"65 bytes, V 1", ethKey, single(eip712Sig(1)), "got V 1"},
		{"65 bytes, V 29", ethKey, single(eip712Sig(29)), "got V 29"},
		{"65 bytes, V 0xff", ethKey, single(eip712Sig(0xff)), "got V 255"},
		{"63 bytes", ethKey, single(ethSig()[:63]), "must be 64 bytes (R || S), or 65 bytes (R || S || V) for an EIP-712 signature, got 63"},
		{"66 bytes", ethKey, single(append(eip712Sig(27), 0)), "got 66"},
		{"empty", ethKey, single(nil), "got 0"},
		{"secp256k1 key: left to its own verification", cosmosKey, single(make([]byte, 65)), ""},
		{"multisig, canonical members", multisigKey, multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()), 1: single(eip712Sig(28))}), ""},
		{"multisig, cosmos member", multisigKey, multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()), 2: single(make([]byte, 64))}), ""},
		{"multisig, member with V 0", multisigKey, multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()), 1: single(eip712Sig(0))}), "multisig member 1: a 65-byte eth_secp256k1 signature must be an EIP-712 signature"},
		{"multisig, 63-byte member", multisigKey, multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()[:63]), 2: single(make([]byte, 64))}), "multisig member 0: eth_secp256k1 signature must be 64 bytes"},
		{"nested multisig, bad member", nestedKey, multiSig(t, nestedMembers, map[int]signing.SignatureData{
			0: multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()), 1: single(eip712Sig(1))}),
		}), "multisig member 0: multisig member 1: a 65-byte eth_secp256k1 signature must be an EIP-712 signature"},
		{"nested multisig, canonical", nestedKey, multiSig(t, nestedMembers, map[int]signing.SignatureData{1: single(ethSig())}), ""},
		{"structural mismatch: left to verification", ethKey, multiSig(t, members, map[int]signing.SignatureData{0: single(eip712Sig(0))}), ""},
		{"multisig, unselected trailing signature", multisigKey, withExtraSignature(multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()), 1: single(ethSig())})), "multisig carries 3 signatures for 2 members marked in its bit array"},
		{"multisig, fewer signatures than marked", multisigKey, withoutLastSignature(multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()), 1: single(ethSig())})), "multisig carries 1 signatures for 2 members marked"},
		{"multisig, padding bit set", multisigKey, withBitArray(multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()), 1: single(ethSig())}), func(b *cryptotypes.CompactBitArray) {
			b.Elems[0] |= 0x01
		}), "multisig bit array has a bit set past its last member"},
		{"multisig, non-canonical bit count encoding", multisigKey, withBitArray(multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()), 1: single(ethSig())}), func(b *cryptotypes.CompactBitArray) {
			b.Elems = nil
			b.ExtraBitsStored = 11 // (0-1)*8 + 11: still 3 bits
		}), "multisig bit array is not canonically encoded"},
		{"nested multisig, unselected trailing signature", nestedKey, multiSig(t, nestedMembers, map[int]signing.SignatureData{
			0: withExtraSignature(multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()), 1: single(ethSig())})),
		}), "multisig member 0: multisig carries 3 signatures for 2 members marked"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := cosmos.CheckSignatureEncoding(tc.pubKey, tc.data)
			if tc.errMsg == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.errMsg)
		})
	}
}

func withExtraSignature(data *signing.MultiSignatureData) *signing.MultiSignatureData {
	data.Signatures = append(data.Signatures, single(ethSig()))
	return data
}

func withoutLastSignature(data *signing.MultiSignatureData) *signing.MultiSignatureData {
	data.Signatures = data.Signatures[:len(data.Signatures)-1]
	return data
}

func withBitArray(data *signing.MultiSignatureData, change func(*cryptotypes.CompactBitArray)) *signing.MultiSignatureData {
	change(data.BitArray)
	return data
}

type accountKeeperStub struct {
	anteinterfaces.AccountKeeper
	accounts map[string]sdk.AccountI
}

func (ak accountKeeperStub) GetAccount(_ context.Context, addr sdk.AccAddress) sdk.AccountI {
	return ak.accounts[addr.String()]
}

func TestSignatureEncodingDecorator(t *testing.T) {
	txCfg := encoding.MakeConfig(constants.ExampleChainID.EVMChainID).TxConfig

	ethKey := ethPubKey(t)
	members := []cryptotypes.PubKey{ethPubKey(t), ethPubKey(t), ethPubKey(t)}
	multisigKey := kmultisig.NewLegacyAminoPubKey(2, members)
	ak := accountKeeperStub{accounts: map[string]sdk.AccountI{}}
	for i, key := range []cryptotypes.PubKey{ethKey, multisigKey} {
		addr := sdk.AccAddress(key.Address())
		ak.accounts[addr.String()] = authtypes.NewBaseAccount(addr, key, uint64(i), 0)
	}

	buildTx := func(key cryptotypes.PubKey, data signing.SignatureData) sdk.Tx {
		addr := sdk.AccAddress(key.Address())
		builder := txCfg.NewTxBuilder()
		require.NoError(t, builder.SetMsgs(banktypes.NewMsgSend(addr, addr, sdk.NewCoins(sdk.NewCoin("axtc", math.NewInt(1))))))
		require.NoError(t, builder.SetSignatures(signing.SignatureV2{PubKey: key, Data: data}))
		return builder.GetTx()
	}

	decorator := cosmos.NewSignatureEncodingDecorator(ak)
	next := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return ctx, nil }
	ctx := sdk.Context{}

	testCases := []struct {
		name     string
		tx       sdk.Tx
		simulate bool
		errMsg   string
	}{
		{"keyring signature (64 bytes)", buildTx(ethKey, single(ethSig())), false, ""},
		{"EIP-712 signature", buildTx(ethKey, single(eip712Sig(27))), false, ""},
		{"65 bytes, V 1", buildTx(ethKey, single(eip712Sig(1))), false, "signature 0: a 65-byte eth_secp256k1 signature must be an EIP-712 signature with V 27 or 28, got V 1"},
		{"63 bytes", buildTx(ethKey, single(ethSig()[:63])), false, "signature 0: eth_secp256k1 signature must be 64 bytes (R || S), or 65 bytes (R || S || V) for an EIP-712 signature, got 63"},
		{"simulation with an empty signature", buildTx(ethKey, single(nil)), true, ""},
		{"multisig", buildTx(multisigKey, multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()), 2: single(eip712Sig(28))})), false, ""},
		{"multisig with a V 0 member", buildTx(multisigKey, multiSig(t, members, map[int]signing.SignatureData{0: single(ethSig()), 2: single(eip712Sig(0))})), false, "signature 0: multisig member 2: a 65-byte eth_secp256k1 signature must be an EIP-712 signature"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decorator.AnteHandle(ctx, tc.tx, tc.simulate, next)
			if tc.errMsg == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, sdkerrors.ErrUnauthorized)
			require.ErrorContains(t, err, tc.errMsg)
		})
	}
}
