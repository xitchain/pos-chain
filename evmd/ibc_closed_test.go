package evmd

import (
	"testing"

	clienttypes "github.com/lfdt-ibc/ibc-go/v11/modules/core/02-client/types"
	ibcexported "github.com/lfdt-ibc/ibc-go/v11/modules/core/exported"
	"github.com/stretchr/testify/require"
)

// TestIBCClosedByEmptyAllowedClients checks the launch policy enforced by
// scripts/verify-xitcoin-mainnet-genesis.py: with allowed_clients = [] no IBC
// light client can be created, so no connection or channel can be opened.
func TestIBCClosedByEmptyAllowedClients(t *testing.T) {
	app, ctx, _ := upgradeTestApp(t)

	// Control: with the default "*" the same call gets past the allow list and
	// fails later, on the invalid client state.
	app.IBCKeeper.ClientKeeper.SetParams(ctx, clienttypes.DefaultParams())
	_, err := app.IBCKeeper.ClientKeeper.CreateClient(ctx, ibcexported.Tendermint, []byte{1}, []byte{1})
	require.Error(t, err)
	require.NotErrorIs(t, err, clienttypes.ErrInvalidClientType)

	params := clienttypes.NewParams()
	require.NoError(t, params.Validate())
	app.IBCKeeper.ClientKeeper.SetParams(ctx, params)

	for _, clientType := range []string{ibcexported.Tendermint, ibcexported.Localhost, "08-wasm"} {
		_, err := app.IBCKeeper.ClientKeeper.CreateClient(ctx, clientType, []byte{1}, []byte{1})
		require.ErrorIs(t, err, clienttypes.ErrInvalidClientType, clientType)
	}
}
