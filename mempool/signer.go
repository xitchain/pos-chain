package mempool

import (
	"fmt"

	evmtypes "github.com/xitcoin-xtc/pos-chain/x/vm/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/mempool"
	authante "github.com/cosmos/cosmos-sdk/x/auth/ante"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
)

var _ mempool.SignerExtractionAdapter = EthSignerExtractionAdapter{}

// EthSignerExtractionAdapter extracts the sender and nonce of an Ethereum
// transaction, and delegates every other transaction to its fallback.
type EthSignerExtractionAdapter struct {
	fallback mempool.SignerExtractionAdapter
}

// NewEthSignerExtractionAdapter constructs a new EthSignerExtractionAdapter instance
func NewEthSignerExtractionAdapter(fallback mempool.SignerExtractionAdapter) EthSignerExtractionAdapter {
	return EthSignerExtractionAdapter{fallback}
}

// GetSigners returns the EVM tx sender. EIP-7702 authorities are NOT enumerated:
// whether each authorization succeeds on chain (and therefore actually bumps
// the authority's nonce) is unverifiable without chain state — a failed
// authorization does not increment the nonce. Eagerly reporting auth.Nonce
// would falsely evict legitimate pending txs from authorities whose auths
// failed. Async reset catches authority nonce advances instead.
// Non-EVM cosmos txs fall through to the SDK default.
func (s EthSignerExtractionAdapter) GetSigners(tx sdk.Tx) ([]mempool.SignerData, error) {
	if txWithExtensions, ok := tx.(authante.HasExtensionOptionsTx); ok {
		opts := txWithExtensions.GetExtensionOptions()
		if len(opts) > 0 && opts[0].GetTypeUrl() == "/cosmos.evm.vm.v1.ExtensionOptionsEthereumTx" {
			for _, msg := range tx.GetMsgs() {
				if ethMsg, ok := msg.(*evmtypes.MsgEthereumTx); ok {
					return []mempool.SignerData{
						mempool.NewSignerData(
							ethMsg.GetFrom(),
							ethMsg.AsTransaction().Nonce(),
						),
					}, nil
				}
			}
		}
	}

	return s.fallback.GetSigners(tx)
}

var _ mempool.SignerExtractionAdapter = CosmosSignerExtractionAdapter{}

// CosmosSignerExtractionAdapter returns one SignerData per signature of a
// Cosmos transaction, like the SDK's DefaultSignerExtractionAdapter, but takes
// each signer's address from the transaction's signers (GetSigners) instead
// of from the public key in its signer info. The SDK lets a transaction omit
// that public key once the account stores it; the default adapter then
// dereferences a nil key and panics. Signer addresses and signatures pair by
// position, as in signature verification.
type CosmosSignerExtractionAdapter struct{}

// NewCosmosSignerExtractionAdapter constructs a new CosmosSignerExtractionAdapter.
func NewCosmosSignerExtractionAdapter() CosmosSignerExtractionAdapter {
	return CosmosSignerExtractionAdapter{}
}

// GetSigners implements mempool.SignerExtractionAdapter.
func (CosmosSignerExtractionAdapter) GetSigners(tx sdk.Tx) ([]mempool.SignerData, error) {
	sigTx, ok := tx.(authsigning.SigVerifiableTx)
	if !ok {
		return nil, fmt.Errorf("tx of type %T does not implement SigVerifiableTx", tx)
	}
	sigs, err := sigTx.GetSignaturesV2()
	if err != nil {
		return nil, err
	}
	if len(sigs) == 0 {
		// An Ethereum transaction carries no Cosmos signature.
		return []mempool.SignerData{}, nil
	}
	signers, err := sigTx.GetSigners()
	if err != nil {
		return nil, err
	}
	if len(signers) != len(sigs) {
		return nil, fmt.Errorf("tx has %d signers and %d signatures", len(signers), len(sigs))
	}
	data := make([]mempool.SignerData, len(sigs))
	for i, sig := range sigs {
		data[i] = mempool.NewSignerData(signers[i], sig.Sequence)
	}
	return data, nil
}
