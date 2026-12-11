package cmd

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/xitcoin-xtc/pos-chain/evmd/config"

	"github.com/cosmos/cosmos-sdk/client/flags"
)

// `xitcoind init --chain-id <id>` on a new home must write the EVM chain ID
// of that network to app.toml, not the testnet default from an empty
// client.toml.
func TestCommandChainIDReadsInitFlag(t *testing.T) {
	cmd := &cobra.Command{Use: "init"}
	cmd.Flags().String(flags.FlagChainID, "", "")
	require.Equal(t, "from-client-toml", commandChainID(cmd, "from-client-toml"))

	require.NoError(t, cmd.Flags().Set(flags.FlagChainID, config.MainnetCosmosChainID))
	require.Equal(t, config.MainnetEVMChainID, config.DefaultEVMChainID(commandChainID(cmd, "")))

	require.NoError(t, cmd.Flags().Set(flags.FlagChainID, config.PQTestnetCosmosChainID))
	require.Equal(t, config.PQTestnetEVMChainID, config.DefaultEVMChainID(commandChainID(cmd, "")))

	// A command without the flag keeps client.toml.
	require.Equal(t, config.TestnetCosmosChainID, commandChainID(&cobra.Command{Use: "start"}, config.TestnetCosmosChainID))
}
