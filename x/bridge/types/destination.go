package types

import (
	"strings"

	"github.com/ethereum/go-ethereum/common"

	errorsmod "cosmossdk.io/errors"
)

// CronosDeadAddress is refused as a release recipient by CronosBridgeVault
// (_isValidRecipient), together with the zero address.
var CronosDeadAddress = common.HexToAddress("0x000000000000000000000000000000000000dEaD")

// ValidateCronosDestination refuses the recipients that
// CronosBridgeVault.release refuses whatever the deployment (the zero and
// 0x…dEaD addresses), so the chain never burns native XTC for a release the
// vault is guaranteed to refuse. The deployment-specific refusals (the vault
// itself, and the XTC token contract) are CronosEndpoints, checked by the
// keeper.
func ValidateCronosDestination(destination string) (common.Address, error) {
	destination = strings.TrimSpace(destination)
	if !common.IsHexAddress(destination) {
		return common.Address{}, ErrInvalidCronosDestination
	}
	address := common.HexToAddress(destination)
	if address == (common.Address{}) || address == CronosDeadAddress {
		return common.Address{}, ErrInvalidCronosDestination
	}
	return address, nil
}

// CronosEndpoints are the Cronos contracts of the route that can never
// receive a release: Vault is the CronosBridgeVault, whose release reverts for
// recipient == vault (it checks the exact balance change of the recipient),
// and Asset is the Cronos XTC token contract, to which a release would lock
// the XTC for good. An outbound transfer to either address is refused before
// anything is burned. Both are optional; an empty field refuses nothing.
//
// They are kept outside RouteConfig so that the update_route_config payload
// hash (sha256 of the JSON RouteConfig) and every signed control action stay
// exactly as before. They are set by genesis (cronos_vault, cronos_asset) or
// by a chain upgrade, and stored at KeyCronosEndpoints.
type CronosEndpoints struct {
	Vault string `json:"vault,omitempty"`
	Asset string `json:"asset,omitempty"`
}

// IsEmpty reports whether no endpoint is set.
func (e CronosEndpoints) IsEmpty() bool { return e.Vault == "" && e.Asset == "" }

// Validate requires each set endpoint to be an exactly spelled EVM address
// (no surrounding whitespace) that the vault could otherwise release to, and
// the two endpoints to differ.
func (e CronosEndpoints) Validate() error {
	for _, value := range []string{e.Vault, e.Asset} {
		if value == "" {
			continue
		}
		if !common.IsHexAddress(value) {
			return errorsmod.Wrap(ErrInvalidRouteConfig, "Cronos endpoint must be an EVM address")
		}
		address := common.HexToAddress(value)
		if address == (common.Address{}) || address == CronosDeadAddress {
			return errorsmod.Wrap(ErrInvalidRouteConfig, "Cronos endpoint must not be the zero or 0x…dEaD address")
		}
	}
	if e.Vault != "" && e.Asset != "" && common.HexToAddress(e.Vault) == common.HexToAddress(e.Asset) {
		return errorsmod.Wrap(ErrInvalidRouteConfig, "Cronos vault and asset must differ")
	}
	return nil
}

// RefuseDestination returns ErrInvalidCronosDestination when destination is
// one of the endpoints.
func (e CronosEndpoints) RefuseDestination(destination common.Address) error {
	if e.Vault != "" && destination == common.HexToAddress(e.Vault) {
		return errorsmod.Wrap(ErrInvalidCronosDestination, "the destination is the Cronos bridge vault")
	}
	if e.Asset != "" && destination == common.HexToAddress(e.Asset) {
		return errorsmod.Wrap(ErrInvalidCronosDestination, "the destination is the Cronos XTC token contract")
	}
	return nil
}
