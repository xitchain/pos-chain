package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNetworkAuthorities(t *testing.T) {
	authority, err := AdministrativeAuthority(TestnetCosmosChainID)
	require.NoError(t, err)
	require.Equal(t, TestnetAdministrativeMultisigAddress, authority)

	authority, err = AdministrativeAuthority(MainnetCosmosChainID)
	require.NoError(t, err)
	require.Equal(t, MainnetAdministrativeMultisigAddress, authority)

	// Without an authority the mainnet chain ID is refused, and a testnet
	// multisig can never become the mainnet authority.
	saved := Mainnet
	t.Cleanup(func() { Mainnet = saved })
	Mainnet.AdministrativeAuthority = ""
	_, err = AdministrativeAuthority(MainnetCosmosChainID)
	require.ErrorContains(t, err, "not configured")
	for _, testnet := range []string{TestnetAdministrativeMultisigAddress, PQTestnetAdministrativeMultisigAddress} {
		Mainnet.AdministrativeAuthority = testnet
		_, err = AdministrativeAuthority(MainnetCosmosChainID)
		require.ErrorContains(t, err, "must not use the testnet administrative multisig")
	}

	// Development and test chains keep the previous default.
	authority, err = AdministrativeAuthority("xitcoin-local-1")
	require.NoError(t, err)
	require.Equal(t, TestnetAdministrativeMultisigAddress, authority)
}

func TestNetworkEVMChainIDs(t *testing.T) {
	require.Equal(t, uint64(101089), DefaultEVMChainID(TestnetCosmosChainID))
	require.Equal(t, uint64(101088), DefaultEVMChainID(MainnetCosmosChainID))
	require.Equal(t, TestnetEVMChainID, DefaultEVMChainID("xitcoin-local-1"))
	require.Equal(t, TestnetEVMChainID, DefaultEVMChainID(""))

	require.NoError(t, ValidateEVMChainID(TestnetCosmosChainID, 101089))
	require.NoError(t, ValidateEVMChainID(MainnetCosmosChainID, 101088))
	require.NoError(t, ValidateEVMChainID("xitcoin-local-1", 262144))
	require.ErrorContains(t, ValidateEVMChainID(TestnetCosmosChainID, 101088), "requires evm.evm-chain-id = 101089")
	require.ErrorContains(t, ValidateEVMChainID(MainnetCosmosChainID, 101089), "requires evm.evm-chain-id = 101088")
}

func TestPQTestnetNetwork(t *testing.T) {
	network, known := KnownNetwork(PQTestnetCosmosChainID)
	require.True(t, known)
	require.Equal(t, PQTestnet, network)

	authority, err := AdministrativeAuthority(PQTestnetCosmosChainID)
	require.NoError(t, err)
	require.Equal(t, PQTestnetAdministrativeMultisigAddress, authority)
	require.NotEqual(t, TestnetAdministrativeMultisigAddress, authority)

	// Its own EVM chain ID, distinct from the other public networks.
	require.Equal(t, PQTestnetEVMChainID, DefaultEVMChainID(PQTestnetCosmosChainID))
	require.NotEqual(t, TestnetEVMChainID, PQTestnetEVMChainID)
	require.NotEqual(t, MainnetEVMChainID, PQTestnetEVMChainID)
	require.NoError(t, ValidateEVMChainID(PQTestnetCosmosChainID, PQTestnetEVMChainID))
	require.ErrorContains(t, ValidateEVMChainID(PQTestnetCosmosChainID, TestnetEVMChainID), "requires evm.evm-chain-id = 101090")

	// An unset authority refuses the network, and it can never reuse the
	// xitcoin-testnet-v2-1 multisig.
	saved := PQTestnet
	t.Cleanup(func() { PQTestnet = saved })
	PQTestnet.AdministrativeAuthority = ""
	_, err = AdministrativeAuthority(PQTestnetCosmosChainID)
	require.ErrorContains(t, err, "not configured")
	PQTestnet.AdministrativeAuthority = TestnetAdministrativeMultisigAddress
	_, err = AdministrativeAuthority(PQTestnetCosmosChainID)
	require.ErrorContains(t, err, "must not use the testnet administrative multisig")
}
