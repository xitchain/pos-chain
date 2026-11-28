package cosmos

import (
	"bytes"
	"errors"
	"fmt"

	anteinterfaces "github.com/xitcoin-xtc/pos-chain/ante/interfaces"
	"github.com/xitcoin-xtc/pos-chain/crypto/ethsecp256k1"

	errorsmod "cosmossdk.io/errors"

	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/crypto/types/multisig"
	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authante "github.com/cosmos/cosmos-sdk/x/auth/ante"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
)

// SignatureEncodingDecorator rejects a Cosmos transaction carrying an
// eth_secp256k1 signature, alone or as a multisig member, that is neither
// 64 bytes R || S (a signature over the sign bytes) nor 65 bytes R || S || V
// with V 27 or 28 (an EIP-712 signature). Signature verification
// (ethsecp256k1.PubKey.VerifySignature) then accepts one encoding for the
// signed content, so a signed transaction has a single valid encoding and a
// single hash: a copy of a broadcast transaction with a V byte appended,
// removed or changed can no longer be included in its place.
//
// The decorator reports the encoding error before signature verification,
// which would reject the transaction anyway, so that wallets see what to fix.
//
// CONTRACT: Pubkeys are set in context for all signers before this decorator
// runs (SetPubKeyDecorator).
type SignatureEncodingDecorator struct {
	ak anteinterfaces.AccountKeeper
}

// NewSignatureEncodingDecorator creates a new SignatureEncodingDecorator.
func NewSignatureEncodingDecorator(ak anteinterfaces.AccountKeeper) SignatureEncodingDecorator {
	return SignatureEncodingDecorator{ak: ak}
}

// protoTxProvider exposes the raw signatures of a decoded transaction.
type protoTxProvider interface {
	GetProtoTx() *txtypes.Tx
}

// AnteHandle implements sdk.AnteDecorator.
//
// A simulation runs the same reads as an execution and skips only the
// verdict (its signatures are empty), so that it consumes the same gas.
func (d SignatureEncodingDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	sigTx, ok := tx.(authsigning.SigVerifiableTx)
	if !ok {
		return ctx, errorsmod.Wrap(errortypes.ErrTxDecode, "invalid transaction type")
	}
	sigs, err := sigTx.GetSignaturesV2()
	if err != nil {
		return ctx, err
	}
	signers, err := sigTx.GetSigners()
	if err != nil {
		return ctx, err
	}
	if len(sigs) != len(signers) {
		return ctx, errorsmod.Wrapf(errortypes.ErrUnauthorized, "invalid number of signer;  expected: %d, got %d", len(signers), len(sigs))
	}
	var rawSigs [][]byte
	if provider, ok := tx.(protoTxProvider); ok && provider.GetProtoTx() != nil {
		rawSigs = provider.GetProtoTx().Signatures
	}

	for i, sig := range sigs {
		// The key of the signer info; the stored one when the transaction
		// omits it (SetPubKeyDecorator has checked that both belong to the
		// signer).
		pubKey := sig.PubKey
		if pubKey == nil {
			acc, err := authante.GetSignerAcc(ctx, d.ak, signers[i])
			if err != nil {
				return ctx, err
			}
			pubKey = acc.GetPubKey()
		}
		if simulate || pubKey == nil {
			// A missing key is reported by signature verification.
			continue
		}
		if err := CheckSignatureEncoding(pubKey, sig.Data); err != nil {
			return ctx, errorsmod.Wrapf(errortypes.ErrUnauthorized, "signature %d: %s", i, err)
		}
		if multi, ok := sig.Data.(*signing.MultiSignatureData); ok && i < len(rawSigs) {
			if err := checkMultiSignatureBytes(rawSigs[i], multi); err != nil {
				return ctx, errorsmod.Wrapf(errortypes.ErrUnauthorized, "signature %d: %s", i, err)
			}
		}
	}

	return next(ctx, tx, simulate)
}

// CheckSignatureEncoding checks the encoding of every eth_secp256k1
// signature in data, including the members of a multisig and of nested
// multisigs, and that a multisig carries exactly one signature per member
// marked in a canonically encoded bit array: the SDK ignores signatures
// beyond the marked members and padding bits, which would otherwise let a
// third party re-encode a multisig transaction. Structural mismatches
// between the key and the signature data are left to signature
// verification, which rejects them.
func CheckSignatureEncoding(pubKey cryptotypes.PubKey, data signing.SignatureData) error {
	switch pk := pubKey.(type) {
	case *ethsecp256k1.PubKey:
		single, ok := data.(*signing.SingleSignatureData)
		if !ok {
			return nil
		}
		return ethsecp256k1.ValidateSignatureEncoding(single.Signature)
	case multisig.PubKey:
		multi, ok := data.(*signing.MultiSignatureData)
		if !ok || multi.BitArray == nil {
			return nil
		}
		members := pk.GetPubKeys()
		count := multi.BitArray.Count()
		if count != len(members) {
			return nil
		}
		if err := checkCanonicalBitArray(multi.BitArray); err != nil {
			return err
		}
		if marked := multi.BitArray.NumTrueBitsBefore(count); len(multi.Signatures) != marked {
			return fmt.Errorf("multisig carries %d signatures for %d members marked in its bit array", len(multi.Signatures), marked)
		}
		next := 0
		for i, member := range members {
			if !multi.BitArray.GetIndex(i) {
				continue
			}
			if err := CheckSignatureEncoding(member, multi.Signatures[next]); err != nil {
				return errorsmod.Wrapf(err, "multisig member %d", i)
			}
			next++
		}
	}
	return nil
}

// checkCanonicalBitArray requires the encoding that NewCompactBitArray
// produces: as many bytes as the bits need, ExtraBitsStored = bits mod 8 and
// no bit set past the last member.
func checkCanonicalBitArray(bitArray *cryptotypes.CompactBitArray) error {
	count := bitArray.Count()
	if bitArray.ExtraBitsStored > 7 || len(bitArray.Elems) != (count+7)/8 {
		return errors.New("multisig bit array is not canonically encoded")
	}
	if extra := bitArray.ExtraBitsStored; extra > 0 {
		if padding := byte(1)<<(8-extra) - 1; bitArray.Elems[len(bitArray.Elems)-1]&padding != 0 {
			return errors.New("multisig bit array has a bit set past its last member")
		}
	}
	return nil
}

// checkMultiSignatureBytes requires the canonical protobuf encoding of a
// MultiSignature (and of nested ones): the SDK decoder also accepts, for
// example, non-minimal length prefixes, which are another encoding of the
// same signatures.
func checkMultiSignatureBytes(raw []byte, data *signing.MultiSignatureData) error {
	var decoded cryptotypes.MultiSignature
	if err := decoded.Unmarshal(raw); err != nil {
		// The SDK decoder already rejected it.
		return nil
	}
	canonical, err := decoded.Marshal()
	if err != nil {
		return err
	}
	if !bytes.Equal(canonical, raw) {
		return errors.New("multisig signature is not canonically encoded")
	}
	for i, sub := range data.Signatures {
		if nested, ok := sub.(*signing.MultiSignatureData); ok && i < len(decoded.Signatures) {
			if err := checkMultiSignatureBytes(decoded.Signatures[i], nested); err != nil {
				return err
			}
		}
	}
	return nil
}
