package integration

import (
	"testing"

	"github.com/stretchr/testify/require"

	abci "github.com/cometbft/cometbft/abci/types"

	evm "github.com/xitcoin-xtc/pos-chain"
	"github.com/xitcoin-xtc/pos-chain/evmd"
	evmmempool "github.com/xitcoin-xtc/pos-chain/mempool"
	"github.com/xitcoin-xtc/pos-chain/testutil/integration/evm/grpc"
	"github.com/xitcoin-xtc/pos-chain/testutil/integration/evm/network"
	testkeyring "github.com/xitcoin-xtc/pos-chain/testutil/keyring"
	evmtypes "github.com/xitcoin-xtc/pos-chain/x/vm/types"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
)

// mirroredApp is a node with the application (EVM) mempool that feeds every
// InitChain, FinalizeBlock and Commit request it receives to a second node,
// whose application mempool is disabled by its configuration. Both nodes
// execute the same chain; their results must be identical.
type mirroredApp struct {
	*evmd.EVMD
	mirror *evmd.EVMD

	results       []*abci.ResponseFinalizeBlock
	mirrorResults []*abci.ResponseFinalizeBlock
}

// testConfigResetter resets the process-wide EVM configuration; it is only
// implemented with the test build tag.
type testConfigResetter interface{ ResetTestConfig() }

func (a *mirroredApp) InitChain(req *abci.RequestInitChain) (*abci.ResponseInitChain, error) {
	if _, err := a.mirror.InitChain(req); err != nil {
		return nil, err
	}
	// Both nodes set the same process-wide EVM coin configuration at genesis;
	// the test configuration refuses a second set without a reset, which
	// also clears the chain configuration set when the apps were created.
	chainConfig := evmtypes.GetChainConfig()
	var configurator testConfigResetter = evmtypes.NewEVMConfigurator()
	configurator.ResetTestConfig()
	if err := evmtypes.SetChainConfig(chainConfig); err != nil {
		return nil, err
	}
	return a.EVMD.InitChain(req)
}

func (a *mirroredApp) FinalizeBlock(req *abci.RequestFinalizeBlock) (*abci.ResponseFinalizeBlock, error) {
	mirrored, err := a.mirror.FinalizeBlock(req)
	if err != nil {
		return nil, err
	}
	res, err := a.EVMD.FinalizeBlock(req)
	if err != nil {
		return nil, err
	}
	a.results = append(a.results, res)
	a.mirrorResults = append(a.mirrorResults, mirrored)
	return res, nil
}

func (a *mirroredApp) Commit() (*abci.ResponseCommit, error) {
	if _, err := a.mirror.Commit(); err != nil {
		return nil, err
	}
	return a.EVMD.Commit()
}

func newMirroredNetwork(t *testing.T, keyring testkeyring.Keyring) (*network.UnitTestNetwork, *mirroredApp) {
	t.Helper()
	var app *mirroredApp
	create := func(chainID string, evmChainID uint64, opts ...func(*baseapp.BaseApp)) evm.EvmApp {
		withMempool, ok := CreateEvmd(chainID, evmChainID, opts...).(*evmd.EVMD)
		require.True(t, ok)
		withoutMempool, ok := CreateEvmdWithoutAppMempool(chainID, evmChainID, opts...).(*evmd.EVMD)
		require.True(t, ok)
		app = &mirroredApp{EVMD: withMempool, mirror: withoutMempool}
		return app
	}
	nw := network.NewUnitTestNetwork(create, network.WithPreFundedAccounts(keyring.GetAllAccAddrs()...))
	_, withMempool := app.GetMempool().(*evmmempool.Mempool)
	require.True(t, withMempool, "the first node runs the application mempool")
	require.Nil(t, app.mirror.EVMMempool, "the second node runs without it")
	return nw, app
}

// requireSameExecution checks that both nodes produced the same results and
// application hash for every block so far.
func requireSameExecution(t *testing.T, app *mirroredApp) {
	t.Helper()
	require.Len(t, app.mirrorResults, len(app.results))
	for i := range app.results {
		require.Equal(t, app.mirrorResults[i].AppHash, app.results[i].AppHash, "block %d app hash", i)
		require.Equal(t, len(app.mirrorResults[i].TxResults), len(app.results[i].TxResults), "block %d", i)
		for j, res := range app.results[i].TxResults {
			mirrored := app.mirrorResults[i].TxResults[j]
			require.Equal(t, mirrored.Code, res.Code, "block %d tx %d: %s / %s", i, j, mirrored.Log, res.Log)
			require.Equal(t, mirrored.GasUsed, res.GasUsed, "block %d tx %d", i, j)
			require.Equal(t, mirrored.Data, res.Data, "block %d tx %d", i, j)
		}
	}
}

// TestTxWithoutSignerPublicKeyExecutesTheSameWithAndWithoutTheMempool covers
// a Cosmos transaction whose signer info omits the public key, which the
// SDK allows once the account stores it. Removing it from the application
// mempool during FinalizeBlock used to derive the signer from that missing
// key and panic: the node with the mempool failed the transaction (code
// 111222, fee and sequence consumed, messages not run) while a node without
// it executed the transaction, so the two disagreed on the block's results
// and application hash.
func TestTxWithoutSignerPublicKeyExecutesTheSameWithAndWithoutTheMempool(t *testing.T) {
	keyring := testkeyring.New(2)
	nw, app := newMirroredNetwork(t, keyring)
	chain := signatureTestChain{nw: nw, handler: grpc.NewIntegrationHandler(nw), keyring: keyring}
	sender := keyring.GetKey(1)
	mode := signing.SignMode_SIGN_MODE_DIRECT

	// The first transaction stores the sender's public key.
	builder, signerData := chain.unsignedSend(t, sender.AccAddr, sender.Priv.PubKey(), mode)
	setSingleSignature(t, builder, signerData, mode, keyringSignature(t, sender.Priv, chain.signBytes(t, builder, signerData, mode)))
	requireLands(t, chain, chain.encode(t, builder))

	// The second omits it from the signer info.
	builder, signerData = chain.unsignedSend(t, sender.AccAddr, nil, mode)
	signerData.PubKey = sender.Priv.PubKey()
	sig := keyringSignature(t, sender.Priv, chain.signBytes(t, builder, signerData, mode))
	require.NoError(t, builder.SetSignatures(signing.SignatureV2{
		Data: &signing.SingleSignatureData{SignMode: mode, Signature: sig}, Sequence: signerData.Sequence,
	}))
	signed := chain.encode(t, builder)
	sigs, err := builder.GetTx().GetSignaturesV2()
	require.NoError(t, err)
	require.Nil(t, sigs[0].PubKey, "the signer info carries no public key")

	// The node with the mempool admits it: its pools used to derive the
	// signer from the missing key too.
	check, err := nw.CheckTx(signed)
	require.NoError(t, err)
	require.Zero(t, check.Code, check.Log)

	// Its proposer puts it in a block: the SDK default proposal handler used
	// to derive the signer from the missing key as well.
	header := nw.GetContext().BlockHeader()
	proposal, err := app.PrepareProposal(&abci.RequestPrepareProposal{
		MaxTxBytes: 1 << 20, Height: header.Height + 1, Time: header.Time, ProposerAddress: header.ProposerAddress,
	})
	require.NoError(t, err)
	require.Equal(t, [][]byte{signed}, proposal.Txs)

	before, err := chain.handler.GetBalanceFromBank(sender.AccAddr, nw.GetBaseDenom())
	require.NoError(t, err)
	block, err := nw.NextBlockWithTxs(signed)
	require.NoError(t, err)
	require.Len(t, block.TxResults, 1)
	require.Zero(t, block.TxResults[0].Code, block.TxResults[0].Log)
	after, err := chain.handler.GetBalanceFromBank(sender.AccAddr, nw.GetBaseDenom())
	require.NoError(t, err)
	fee := builder.GetTx().GetFee().AmountOf(nw.GetBaseDenom())
	require.Equal(t, before.Balance.Amount.Sub(fee).SubRaw(1000), after.Balance.Amount, "the message ran")

	requireSameExecution(t, app)
}
