package mempool_test

import (
	"context"
	"crypto/ecdsa"
	"math/big"
	"strconv"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"
	protov2 "google.golang.org/protobuf/proto"

	cmttypes "github.com/cometbft/cometbft/types"

	"github.com/xitcoin-xtc/pos-chain/crypto/ethsecp256k1"
	"github.com/xitcoin-xtc/pos-chain/encoding"
	"github.com/xitcoin-xtc/pos-chain/mempool"
	"github.com/xitcoin-xtc/pos-chain/mempool/txpool/legacypool"
	"github.com/xitcoin-xtc/pos-chain/testutil/constants"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkmempool "github.com/cosmos/cosmos-sdk/types/mempool"
	signingtypes "github.com/cosmos/cosmos-sdk/types/tx/signing"
)

// withoutPublicKeys returns tx with the public key removed from every
// signer info, as the SDK allows once the accounts store their keys.
func withoutPublicKeys(t *testing.T, tx sdk.Tx) sdk.Tx {
	t.Helper()
	txConfig := encoding.MakeConfig(constants.EighteenDecimalsChainID).TxConfig
	builder, err := txConfig.WrapTxBuilder(tx)
	require.NoError(t, err)
	sigs, err := builder.GetTx().GetSignaturesV2()
	require.NoError(t, err)
	for i := range sigs {
		sigs[i].PubKey = nil
	}
	require.NoError(t, builder.SetSignatures(sigs...))
	return builder.GetTx()
}

func generateKeys(t *testing.T, n int) []*ecdsa.PrivateKey {
	t.Helper()
	keys := make([]*ecdsa.PrivateKey, n)
	for i := range keys {
		key, err := crypto.GenerateKey()
		require.NoError(t, err)
		keys[i] = key
	}
	return keys
}

func addressOf(key *ecdsa.PrivateKey) sdk.AccAddress {
	return sdk.AccAddress((&ethsecp256k1.PubKey{Key: crypto.CompressPubkey(&key.PublicKey)}).Address())
}

type notSigVerifiableTx struct{}

func (notSigVerifiableTx) GetMsgs() []sdk.Msg                    { return nil }
func (notSigVerifiableTx) GetMsgsV2() ([]protov2.Message, error) { return nil, nil }

func TestCosmosSignerExtractionAdapter(t *testing.T) {
	txConfig := encoding.MakeConfig(constants.EighteenDecimalsChainID).TxConfig
	keys := generateKeys(t, 3)
	adapter := mempool.NewCosmosSignerExtractionAdapter()

	// With public keys, the result is the SDK default adapter's.
	single := createTestCosmosTx(t, txConfig, keys[0], 7)
	multi := createTestMultiSignerCosmosTx(t, txConfig, keys...)
	for _, tx := range []sdk.Tx{single, multi} {
		expected, err := sdkmempool.NewDefaultSignerExtractionAdapter().GetSigners(tx)
		require.NoError(t, err)
		got, err := adapter.GetSigners(tx)
		require.NoError(t, err)
		require.Equal(t, expected, got)
	}

	// Without public keys, the SDK default adapter panics; this one reads the
	// signers of the transaction.
	for _, tc := range []struct {
		tx       sdk.Tx
		expected []sdkmempool.SignerData
	}{
		{withoutPublicKeys(t, single), []sdkmempool.SignerData{sdkmempool.NewSignerData(addressOf(keys[0]), 7)}},
		{withoutPublicKeys(t, multi), []sdkmempool.SignerData{
			sdkmempool.NewSignerData(addressOf(keys[0]), 0),
			sdkmempool.NewSignerData(addressOf(keys[1]), 1),
			sdkmempool.NewSignerData(addressOf(keys[2]), 2),
		}},
	} {
		require.Panics(t, func() { _, _ = sdkmempool.NewDefaultSignerExtractionAdapter().GetSigners(tc.tx) })
		got, err := adapter.GetSigners(tc.tx)
		require.NoError(t, err)
		require.Equal(t, tc.expected, got)
	}

	// A transaction without Cosmos signatures (as an Ethereum transaction
	// is) has no Cosmos signer, as with the default adapter.
	unsigned := txConfig.NewTxBuilder()
	require.NoError(t, unsigned.SetMsgs(single.GetMsgs()...))
	got, err := adapter.GetSigners(unsigned.GetTx())
	require.NoError(t, err)
	require.Empty(t, got)

	_, err = adapter.GetSigners(notSigVerifiableTx{})
	require.Error(t, err)

	// A signature without a matching signer is an error, not a guess.
	builder := txConfig.NewTxBuilder()
	require.NoError(t, builder.SetMsgs(single.GetMsgs()...))
	sigs, err := single.(interface {
		GetSignaturesV2() ([]signingtypes.SignatureV2, error)
	}).GetSignaturesV2()
	require.NoError(t, err)
	require.NoError(t, builder.SetSignatures(sigs[0], sigs[0]))
	_, err = adapter.GetSigners(builder.GetTx())
	require.ErrorContains(t, err, "tx has 1 signers and 2 signatures")

	// The Ethereum adapter falls back to it for Cosmos transactions.
	got, err = mempool.NewEthSignerExtractionAdapter(adapter).GetSigners(withoutPublicKeys(t, single))
	require.NoError(t, err)
	require.Equal(t, []sdkmempool.SignerData{sdkmempool.NewSignerData(addressOf(keys[0]), 7)}, got)
}

// panickingTx makes every mempool code path that reads its messages panic.
type panickingTx struct{ notSigVerifiableTx }

func (panickingTx) GetMsgs() []sdk.Msg { panic("unreadable transaction") }

// TestMempool_FinalizeRemovalNeverFailsTheTransaction checks that removing a
// transaction during FinalizeBlock, which BaseApp runs between the ante
// handler and the messages, never returns an error or panics, so that the
// mempool, which a node may disable, cannot change a transaction's result.
func TestMempool_FinalizeRemovalNeverFailsTheTransaction(t *testing.T) {
	mp, s := setupMempoolWithAccounts(t, 1)
	txConfig, bus, account := s.txConfig, s.eventBus, s.accounts[0]
	ctx := context.Background()
	finalize := sdkmempool.RemoveReason{Caller: sdkmempool.CallerRunTxFinalize}
	recheck := sdkmempool.RemoveReason{Caller: sdkmempool.CallerRunTxRecheck}

	require.NoError(t, bus.PublishEventNewBlockHeader(cmttypes.EventDataNewBlockHeader{
		Header: cmttypes.Header{Height: 1, Time: time.Now(), ChainID: strconv.Itoa(constants.EighteenDecimalsChainID)},
	}))
	require.NoError(t, mp.GetTxPool().Sync())
	for nonce := uint64(0); nonce < 2; nonce++ {
		require.NoError(t, mp.Insert(ctx, createMsgEthereumTx(t, txConfig, account.key, nonce, big.NewInt(1e8)), sdkmempool.InsertOption{}))
	}
	require.NoError(t, mp.GetTxPool().Sync())
	legacyPool := mp.GetTxPool().Subpools[0].(*legacypool.LegacyPool)
	pending, _ := legacyPool.ContentFrom(account.address)
	require.Len(t, pending, 2)

	// A Cosmos transaction whose signer info omits the public key: its signer
	// is read from the transaction and its nonce advance recorded, which
	// drops the stale EVM transactions at the next block.
	cosmosTx := withoutPublicKeys(t, createTestCosmosTx(t, txConfig, account.key, 1))
	require.NotPanics(t, func() { require.NoError(t, mp.RemoveWithReason(ctx, cosmosTx, finalize)) })
	require.NoError(t, bus.PublishEventNewBlockHeader(cmttypes.EventDataNewBlockHeader{
		Header: cmttypes.Header{Height: 2, Time: time.Now(), ChainID: strconv.Itoa(constants.EighteenDecimalsChainID)},
	}))
	require.NoError(t, mp.GetTxPool().Sync())
	require.Eventually(t, func() bool {
		pending, queued := legacyPool.ContentFrom(account.address)
		return len(pending) == 0 && len(queued) == 0
	}, time.Second, 10*time.Millisecond)

	// A removal that fails or panics is logged and ignored during
	// FinalizeBlock, and still reported to the other callers.
	require.NotPanics(t, func() { require.NoError(t, mp.RemoveWithReason(ctx, panickingTx{}, finalize)) })
	require.NoError(t, mp.RemoveWithReason(ctx, notSigVerifiableTx{}, finalize))
	require.Panics(t, func() { _ = mp.RemoveWithReason(ctx, panickingTx{}, recheck) })
	require.ErrorIs(t, mp.RemoveWithReason(ctx, notSigVerifiableTx{}, recheck), mempool.ErrNoMessages)
}
