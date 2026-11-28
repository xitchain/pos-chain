package ethsecp256k1

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/subtle"
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum/crypto"

	"github.com/xitcoin-xtc/pos-chain/ethereum/eip712"

	errorsmod "cosmossdk.io/errors"

	"github.com/cosmos/cosmos-sdk/codec"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
)

const (
	// PrivKeySize defines the size of the PrivKey bytes
	PrivKeySize = 32
	// PubKeySize defines the size of the PubKey bytes
	PubKeySize = 33
	// KeyType is the string constant for the Secp256k1 algorithm
	KeyType = "eth_secp256k1"
)

// Amino encoding names
const (
	// PrivKeyName defines the amino encoding name for the EthSecp256k1 private key
	PrivKeyName = "os/PrivKeyEthSecp256k1"
	// PubKeyName defines the amino encoding name for the EthSecp256k1 public key
	PubKeyName = "os/PubKeyEthSecp256k1"
)

// ----------------------------------------------------------------------------
// secp256k1 Private Key

var (
	_ cryptotypes.PrivKey  = &PrivKey{}
	_ codec.AminoMarshaler = &PrivKey{}
)

// GenerateKey generates a new random private key. It returns an error upon
// failure.
func GenerateKey() (*PrivKey, error) {
	priv, err := crypto.GenerateKey()
	if err != nil {
		return nil, err
	}

	return &PrivKey{
		Key: crypto.FromECDSA(priv),
	}, nil
}

// Bytes returns the byte representation of the ECDSA Private Key.
func (privKey PrivKey) Bytes() []byte {
	bz := make([]byte, len(privKey.Key))
	copy(bz, privKey.Key)

	return bz
}

// PubKey returns the ECDSA private key's public key. If the privkey is not valid
// it returns a nil value.
func (privKey PrivKey) PubKey() cryptotypes.PubKey {
	ecdsaPrivKey, err := privKey.ToECDSA()
	if err != nil {
		return nil
	}

	return &PubKey{
		Key: crypto.CompressPubkey(&ecdsaPrivKey.PublicKey),
	}
}

// Equals returns true if two ECDSA private keys are equal and false otherwise.
func (privKey PrivKey) Equals(other cryptotypes.LedgerPrivKey) bool {
	return privKey.Type() == other.Type() && subtle.ConstantTimeCompare(privKey.Bytes(), other.Bytes()) == 1
}

// Type returns eth_secp256k1
func (privKey PrivKey) Type() string {
	return KeyType
}

// MarshalAmino overrides Amino binary marshaling.
func (privKey PrivKey) MarshalAmino() ([]byte, error) {
	return privKey.Key, nil
}

// UnmarshalAmino overrides Amino binary marshaling.
func (privKey *PrivKey) UnmarshalAmino(bz []byte) error {
	if len(bz) != PrivKeySize {
		return fmt.Errorf("invalid privkey size, expected %d got %d", PrivKeySize, len(bz))
	}
	privKey.Key = bz

	return nil
}

// MarshalAminoJSON overrides Amino JSON marshaling.
func (privKey PrivKey) MarshalAminoJSON() ([]byte, error) {
	// When we marshal to Amino JSON, we don't marshal the "key" field itself,
	// just its contents (i.e. the key bytes).
	return privKey.MarshalAmino()
}

// UnmarshalAminoJSON overrides Amino JSON marshaling.
func (privKey *PrivKey) UnmarshalAminoJSON(bz []byte) error {
	return privKey.UnmarshalAmino(bz)
}

// Sign creates an ECDSA signature on the secp256k1 curve over SigningDigest(msg)
// in the encoding of a Cosmos transaction signature: 64 bytes R || S with S in
// the lower half of the curve order, without the recovery ID (see
// VerifySignature). This is what the keyring, and so every xitcoind tx, tx
// sign, tx multisign and gentx command, puts into a transaction. Ethereum
// signatures need the recovery ID: use SignRecoverable, or
// RecoverableSignature on the output of a keyring.
func (privKey PrivKey) Sign(msg []byte) ([]byte, error) {
	sig, err := privKey.SignRecoverable(msg)
	if err != nil {
		return nil, err
	}
	return sig[:crypto.RecoveryIDOffset], nil
}

// SignRecoverable creates a recoverable ECDSA signature over
// SigningDigest(msg): 65 bytes R || S || V with a low S and V the recovery ID
// (0 or 1), as go-ethereum's crypto.Sign produces it.
func (privKey PrivKey) SignRecoverable(msg []byte) ([]byte, error) {
	key, err := privKey.ToECDSA()
	if err != nil {
		return nil, err
	}
	return crypto.Sign(SigningDigest(msg), key)
}

// SigningDigest returns the digest that Sign and SignRecoverable sign: msg
// itself when it is a 32-byte digest, its Keccak-256 hash otherwise.
func SigningDigest(msg []byte) []byte {
	if len(msg) == crypto.DigestLength {
		return msg
	}
	return crypto.Keccak256(msg)
}

// RecoverableSignature returns the 65-byte Ethereum form R || S || V (V 0 or
// 1) of a signature by pubKey over the 32-byte digest: it appends the recovery
// ID to a 64-byte R || S, as Sign and the keyring return it, and checks a
// 65-byte signature.
func RecoverableSignature(pubKey cryptotypes.PubKey, digest, sig []byte) ([]byte, error) {
	key, ok := pubKey.(*PubKey)
	if !ok {
		return nil, fmt.Errorf("expected an %s public key, got %T", KeyType, pubKey)
	}
	if len(digest) != crypto.DigestLength {
		return nil, fmt.Errorf("digest must be %d bytes, got %d", crypto.DigestLength, len(digest))
	}
	switch len(sig) {
	case SignatureLength:
		for recoveryID := byte(0); recoveryID <= 1; recoveryID++ {
			candidate := append(append(make([]byte, 0, EIP712SignatureLength), sig...), recoveryID)
			if key.verifyRecoverable(digest, candidate, 0) {
				return candidate, nil
			}
		}
	case EIP712SignatureLength:
		if key.verifyRecoverable(digest, sig, 0) {
			return sig, nil
		}
	}
	return nil, errors.New("signature does not verify for this key and digest")
}

// ToECDSA returns the ECDSA private key as a reference to ecdsa.PrivateKey type.
func (privKey PrivKey) ToECDSA() (*ecdsa.PrivateKey, error) {
	return crypto.ToECDSA(privKey.Bytes())
}

// ----------------------------------------------------------------------------
// secp256k1 Public Key

var (
	_ cryptotypes.PubKey   = &PubKey{}
	_ codec.AminoMarshaler = &PubKey{}
)

// Address returns the address of the ECDSA public key.
// The function will return an empty address if the public key is invalid.
func (pubKey PubKey) Address() cryptotypes.Address {
	pubk, err := crypto.DecompressPubkey(pubKey.Key)
	if err != nil {
		return nil
	}

	return cryptotypes.Address(crypto.PubkeyToAddress(*pubk).Bytes())
}

// Bytes returns the raw bytes of the ECDSA public key.
func (pubKey PubKey) Bytes() []byte {
	bz := make([]byte, len(pubKey.Key))
	copy(bz, pubKey.Key)

	return bz
}

// String implements the fmt.Stringer interface.
func (pubKey PubKey) String() string {
	return fmt.Sprintf("EthPubKeySecp256k1{%X}", pubKey.Key)
}

// Type returns eth_secp256k1
func (pubKey PubKey) Type() string {
	return KeyType
}

// Equals returns true if the pubkey type is the same and their bytes are deeply equal.
func (pubKey PubKey) Equals(other cryptotypes.PubKey) bool {
	return pubKey.Type() == other.Type() && bytes.Equal(pubKey.Bytes(), other.Bytes())
}

// MarshalAmino overrides Amino binary marshaling.
func (pubKey PubKey) MarshalAmino() ([]byte, error) {
	return pubKey.Key, nil
}

// UnmarshalAmino overrides Amino binary marshaling.
func (pubKey *PubKey) UnmarshalAmino(bz []byte) error {
	if len(bz) != PubKeySize {
		return errorsmod.Wrapf(errortypes.ErrInvalidPubKey, "invalid pubkey size, expected %d, got %d", PubKeySize, len(bz))
	}
	pubKey.Key = bz

	return nil
}

// MarshalAminoJSON overrides Amino JSON marshaling.
func (pubKey PubKey) MarshalAminoJSON() ([]byte, error) {
	// When we marshal to Amino JSON, we don't marshal the "key" field itself,
	// just its contents (i.e. the key bytes).
	return pubKey.MarshalAmino()
}

// UnmarshalAminoJSON overrides Amino JSON marshaling.
func (pubKey *PubKey) UnmarshalAminoJSON(bz []byte) error {
	return pubKey.UnmarshalAmino(bz)
}

// Signature encodings accepted by VerifySignature. Each signed message has
// exactly one accepted encoding, so a signed transaction has a single valid
// encoding and a single hash:
//
//   - a signature over the sign bytes (SIGN_MODE_DIRECT,
//     SIGN_MODE_LEGACY_AMINO_JSON) is 64 bytes R || S, as Sign, the keyring,
//     Keplr, Leap, Cosmostation, CosmJS-style signers and Hermes produce it;
//   - a signature over the EIP-712 representation of the sign bytes is 65
//     bytes R || S || V with V the recovery ID plus 27, as eth_signTypedData_v4
//     and the Ledger Ethereum app produce it.
//
// S must be in the lower half of the curve order. Anything else, such as a
// sign-bytes signature with a V byte appended or an EIP-712 signature without
// it, or with another V, would be a second encoding, with another
// transaction hash, of a transaction that the signer signed once.
const (
	// SignatureLength is the length of a signature over the sign bytes: R || S.
	SignatureLength = 64
	// EIP712SignatureLength is the length of an EIP-712 signature: R || S || V.
	EIP712SignatureLength = crypto.SignatureLength
	// EIP712RecoveryOffset is added to the recovery ID in the V byte of an
	// EIP-712 signature.
	EIP712RecoveryOffset byte = 27
)

// ValidateSignatureEncoding reports whether sig has the length (and, for an
// EIP-712 signature, the V byte) of an encoding VerifySignature can accept. It
// does not verify the signature.
func ValidateSignatureEncoding(sig []byte) error {
	switch len(sig) {
	case SignatureLength:
		return nil
	case EIP712SignatureLength:
		if v := sig[crypto.RecoveryIDOffset]; !isEIP712V(v) {
			return fmt.Errorf(
				"a 65-byte eth_secp256k1 signature must be an EIP-712 signature with V 27 or 28, got V %d: "+
					"a signature over the sign bytes is 64 bytes (R || S), without V", v,
			)
		}
		return nil
	default:
		return fmt.Errorf(
			"eth_secp256k1 signature must be 64 bytes (R || S), or 65 bytes (R || S || V) for an EIP-712 signature, got %d",
			len(sig),
		)
	}
}

func isEIP712V(v byte) bool {
	return v == EIP712RecoveryOffset || v == EIP712RecoveryOffset+1
}

// VerifySignature verifies that the ECDSA public key created a given signature over
// the provided message. It will calculate the Keccak256 hash of the message
// prior to verification and approve verification if the signature can be verified
// from either the original message or its EIP-712 representation.
//
// CONTRACT: A signature over the message is 64 bytes [R || S]. A signature
// over its EIP-712 representation is 65 bytes [R || S || V], with V the
// recovery ID of this key plus 27. S must be low (see SignatureLength).
func (pubKey PubKey) VerifySignature(msg, sig []byte) bool {
	return pubKey.verifySignatureECDSA(msg, sig) || pubKey.verifySignatureAsEIP712(msg, sig)
}

// Verifies the signature as an EIP-712 signature by first converting the message payload
// to EIP-712 object bytes, then performing ECDSA verification on the hash. This is to support
// signing a Cosmos payload using EIP-712.
func (pubKey PubKey) verifySignatureAsEIP712(msg, sig []byte) bool {
	// Rejected before the (costlier) EIP-712 conversion of the message.
	if len(sig) != EIP712SignatureLength || !isEIP712V(sig[crypto.RecoveryIDOffset]) {
		return false
	}

	eip712Bytes, err := eip712.GetEIP712BytesForMsg(msg)
	if err != nil {
		return false
	}

	if pubKey.verifyRecoverable(crypto.Keccak256(eip712Bytes), sig, EIP712RecoveryOffset) {
		return true
	}

	// Try verifying the signature using the legacy EIP-712 encoding
	legacyEIP712Bytes, err := eip712.LegacyGetEIP712BytesForMsg(msg)
	if err != nil {
		return false
	}

	return pubKey.verifyRecoverable(crypto.Keccak256(legacyEIP712Bytes), sig, EIP712RecoveryOffset)
}

// Perform standard ECDSA signature verification for the given raw bytes and
// a 64-byte [R || S] signature with a low S.
func (pubKey PubKey) verifySignatureECDSA(msg, sig []byte) bool {
	if len(sig) != SignatureLength {
		return false
	}
	// crypto.VerifySignature rejects a high S.
	return crypto.VerifySignature(pubKey.Key, crypto.Keccak256(msg), sig)
}

// verifyRecoverable accepts only sig = R || S || V over the 32-byte hash where
// (R, S) is a low-S signature by this key and V - offset is its recovery ID.
func (pubKey PubKey) verifyRecoverable(hash, sig []byte, offset byte) bool {
	if len(sig) != EIP712SignatureLength {
		return false
	}
	v := sig[crypto.RecoveryIDOffset]
	if v != offset && v != offset+1 {
		return false
	}

	// (R, S) must be a valid low-S signature by this key.
	if !crypto.VerifySignature(pubKey.Key, hash, sig[:crypto.RecoveryIDOffset]) {
		return false
	}

	// V must be the recovery ID: only one of the two values recovers this key.
	recoverable := make([]byte, EIP712SignatureLength)
	copy(recoverable, sig)
	recoverable[crypto.RecoveryIDOffset] = v - offset
	recovered, err := crypto.Ecrecover(hash, recoverable)
	if err != nil {
		return false
	}
	return bytes.Equal(recovered, pubKey.uncompressed())
}

// uncompressed returns the 65-byte uncompressed encoding of the key, which
// crypto.Ecrecover returns, or nil if the key does not parse. Keys are stored
// compressed; crypto.VerifySignature also parses an uncompressed key, so it
// is accepted here too.
func (pubKey PubKey) uncompressed() []byte {
	switch len(pubKey.Key) {
	case PubKeySize:
		key, err := crypto.DecompressPubkey(pubKey.Key)
		if err != nil {
			return nil
		}
		return crypto.FromECDSAPub(key)
	case 65:
		if _, err := crypto.UnmarshalPubkey(pubKey.Key); err != nil {
			return nil
		}
		return pubKey.Key
	default:
		return nil
	}
}
