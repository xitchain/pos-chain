package types

import (
	"crypto/sha256"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	errorsmod "cosmossdk.io/errors"
)

// MaxGuardianPauseWindowSeconds bounds how far ahead of the block time a
// guardian pause may expire when it is applied: 24 hours. A signed pause is
// therefore usable for at most one day, and a guardian signature that leaks
// cannot be held back to pause the route long after it was produced. A pause
// signed with a later expiry is refused until the block time is within the
// window.
const MaxGuardianPauseWindowSeconds int64 = 24 * 60 * 60

// GuardianPauseAction can request a suspension only. It cannot change limits,
// resume a route, transfer assets, mint, or access reserves.
type GuardianPauseAction struct {
	RouteID     string `json:"route_id"`
	Nonce       uint64 `json:"nonce"`
	ExpiresUnix int64  `json:"expires_unix"`
}

func (a GuardianPauseAction) Validate() error {
	if !validRouteID(a.RouteID) {
		return ErrInvalidRouteID
	}
	if a.Nonce == 0 {
		return errorsmod.Wrap(ErrInvalidGuardianPause, "guardian pause nonce must be positive")
	}
	if a.ExpiresUnix <= 0 {
		return errorsmod.Wrap(ErrInvalidGuardianPause, "guardian pause expiry must be positive")
	}
	return nil
}

// ValidateWindow checks the expiry against the block time nowUnix: the pause
// must not have expired and must expire within MaxGuardianPauseWindowSeconds.
func (a GuardianPauseAction) ValidateWindow(nowUnix int64) error {
	if nowUnix >= a.ExpiresUnix {
		return ErrGuardianPauseExpired
	}
	if a.ExpiresUnix-nowUnix > MaxGuardianPauseWindowSeconds {
		return errorsmod.Wrap(ErrInvalidGuardianPause, "guardian pause expiry is more than 24 hours after the block time")
	}
	return nil
}

// ValidateGuardianPauseKey checks the two route configuration fields a
// guardian pause needs: the route ID it is bound to and the guardian address
// that must have signed it. A pause does not depend on the rest of the
// configuration (signers, limits), so a stored configuration that fails a
// later, stricter validation can still be paused.
func ValidateGuardianPauseKey(routeID, guardian string) error {
	if !validRouteID(routeID) {
		return ErrInvalidRouteID
	}
	if !common.IsHexAddress(guardian) {
		return errorsmod.Wrap(ErrInvalidRouteConfig, "invalid bridge guardian")
	}
	return nil
}

// ID contains every signed pause field and the network-specific guardian
// domain of chainID.
func (a GuardianPauseAction) ID(chainID string) ([32]byte, error) {
	if err := a.Validate(); err != nil {
		return [32]byte{}, err
	}
	domain, err := GuardianPauseDomain(chainID)
	if err != nil {
		return [32]byte{}, err
	}
	payload := strings.Join([]string{domain, a.RouteID, strconv.FormatUint(a.Nonce, 10), strconv.FormatInt(a.ExpiresUnix, 10)}, "\x00")
	return sha256.Sum256([]byte(payload)), nil
}

// GuardianPauseDigest is keccak256(GuardianPauseDomain(chainID) || ID(chainID)).
func GuardianPauseDigest(action GuardianPauseAction, chainID string) (common.Hash, error) {
	id, err := action.ID(chainID)
	if err != nil {
		return common.Hash{}, err
	}
	domain, err := GuardianPauseDomain(chainID)
	if err != nil {
		return common.Hash{}, err
	}
	return crypto.Keccak256Hash([]byte(domain), id[:]), nil
}

// VerifyGuardianPause verifies a single signature from the dedicated guardian.
func VerifyGuardianPause(action GuardianPauseAction, chainID, guardian string, signature []byte) (common.Address, error) {
	if !common.IsHexAddress(guardian) {
		return common.Address{}, errorsmod.Wrap(ErrInvalidRouteConfig, "invalid bridge guardian")
	}
	digest, err := GuardianPauseDigest(action, chainID)
	if err != nil {
		return common.Address{}, err
	}
	recovered, err := recoverSigner(digest, signature)
	if err != nil {
		return common.Address{}, err
	}
	if recovered != common.HexToAddress(guardian) {
		return common.Address{}, errorsmod.Wrap(ErrInvalidApprovals, "pause approval is not from the configured guardian")
	}
	return recovered, nil
}
