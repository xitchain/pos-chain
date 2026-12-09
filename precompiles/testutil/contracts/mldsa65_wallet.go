package contracts

import (
	contractutils "github.com/xitcoin-xtc/pos-chain/contracts/utils"
	evmtypes "github.com/xitcoin-xtc/pos-chain/x/vm/types"
)

// LoadMLDSA65WalletContract loads the example ML-DSA-65 smart-contract wallet.
func LoadMLDSA65WalletContract() (evmtypes.CompiledContract, error) {
	return contractutils.LoadContractFromJSONFile("MLDSA65Wallet.json")
}
