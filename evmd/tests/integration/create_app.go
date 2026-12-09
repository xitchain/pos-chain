package integration

import (
	"encoding/json"
	"os"

	ibctesting "github.com/lfdt-ibc/ibc-go/v11/testing"

	"github.com/xitcoin-xtc/pos-chain"
	"github.com/xitcoin-xtc/pos-chain/evmd"
	evmconfig "github.com/xitcoin-xtc/pos-chain/evmd/config"
	srvflags "github.com/xitcoin-xtc/pos-chain/server/flags"
	"github.com/xitcoin-xtc/pos-chain/testutil/constants"
	feemarkettypes "github.com/xitcoin-xtc/pos-chain/x/feemarket/types"

	dbm "github.com/cosmos/cosmos-db"

	"cosmossdk.io/log/v2"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sdkserver "github.com/cosmos/cosmos-sdk/server"
	simutils "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

func init() {
	cfg := sdk.GetConfig()
	evmconfig.SetBech32Prefixes(cfg)
	evmconfig.SetBip44CoinType(cfg)
}

// CreateEvmd creates an evm app for integration tests
func CreateEvmd(chainID string, evmChainID uint64, customBaseAppOptions ...func(*baseapp.BaseApp)) evm.EvmApp {
	return createEvmd(chainID, evmChainID, nil, customBaseAppOptions...)
}

// CreateEvmdWithoutAppMempool creates an evm app whose application mempool
// is disabled by the node configuration (mempool max-txs below zero), so
// that it uses the Cosmos SDK no-op mempool. A node operator may run a node
// this way; it must execute every block exactly as a node with the mempool.
func CreateEvmdWithoutAppMempool(chainID string, evmChainID uint64, customBaseAppOptions ...func(*baseapp.BaseApp)) evm.EvmApp {
	return createEvmd(chainID, evmChainID, map[string]any{sdkserver.FlagMempoolMaxTxs: -1}, customBaseAppOptions...)
}

func createEvmd(chainID string, evmChainID uint64, extraAppOptions map[string]any, customBaseAppOptions ...func(*baseapp.BaseApp)) evm.EvmApp {
	// A temporary home directory is created and used to prevent race conditions
	// related to home directory locks in chains that use the WASM module.
	defaultNodeHome, err := os.MkdirTemp("", "evmd-temp-homedir")
	if err != nil {
		panic(err)
	}

	db := dbm.NewMemDB()
	logger := log.NewNopLogger()
	loadLatest := true
	appOptions := NewAppOptionsWithFlagHomeAndChainID(defaultNodeHome, evmChainID)
	for key, value := range extraAppOptions {
		appOptions[key] = value
	}
	// Legacy integration suites submit governance proposals; release
	// binaries cannot enable this.
	evmd.EnableGovernanceProposalSubmissionForTests(true)

	baseAppOptions := append(customBaseAppOptions, baseapp.SetChainID(chainID))

	// Start the app
	app := evmd.NewExampleApp(
		logger,
		db,
		loadLatest,
		appOptions,
		baseAppOptions...,
	)

	// Prepare the client context
	clientCtx := client.Context{}.WithChainID(constants.ExampleChainID.ChainID).
		WithHeight(1).
		WithTxConfig(app.GetTxConfig())

	// Get the mempool and set the client context if supported
	if m, ok := app.GetMempool().(interface{ SetClientCtx(client.Context) }); ok && m != nil {
		m.SetClientCtx(clientCtx)
	}

	return app
}

// SetupEvmd initializes a new evmd app with default genesis state.
// It is used in IBC integration tests to create a new evmd app instance.
func SetupEvmd() (ibctesting.TestingApp, map[string]json.RawMessage) {
	defaultNodeHome, err := os.MkdirTemp("", "evmd-temp-homedir")
	if err != nil {
		panic(err)
	}

	app := evmd.NewExampleApp(
		log.NewNopLogger(),
		dbm.NewMemDB(),
		true,
		NewAppOptionsWithFlagHomeAndChainID(defaultNodeHome, constants.EighteenDecimalsChainID),
	)
	// disable base fee for testing
	genesisState := app.DefaultGenesis()
	fmGen := feemarkettypes.DefaultGenesisState()
	fmGen.Params.NoBaseFee = true
	genesisState[feemarkettypes.ModuleName] = app.AppCodec().MustMarshalJSON(fmGen)
	stakingGen := stakingtypes.DefaultGenesisState()
	stakingGen.Params.BondDenom = constants.ExampleAttoDenom
	stakingGen.Params.KeyRotationFee.Denom = constants.ExampleAttoDenom
	genesisState[stakingtypes.ModuleName] = app.AppCodec().MustMarshalJSON(stakingGen)
	mintGen := minttypes.DefaultGenesisState()
	mintGen.Params.MintDenom = constants.ExampleAttoDenom
	genesisState[minttypes.ModuleName] = app.AppCodec().MustMarshalJSON(mintGen)

	return app, genesisState
}

func NewAppOptionsWithFlagHomeAndChainID(home string, evmChainID uint64) simutils.AppOptionsMap {
	return simutils.AppOptionsMap{
		flags.FlagHome:                              home,
		srvflags.EVMChainID:                         evmChainID,
		srvflags.EVMMempoolInsertQueueSize:          5000,
		srvflags.EVMMempoolPendingTxProposalTimeout: "250ms",
	}
}
