package mldsa65

import (
	"testing"

	evm "github.com/xitcoin-xtc/pos-chain"
	"github.com/xitcoin-xtc/pos-chain/evmd/tests/integration"
	"github.com/xitcoin-xtc/pos-chain/tests/integration/precompiles/mldsa65"
	testapp "github.com/xitcoin-xtc/pos-chain/testutil/app"
)

func TestMLDSA65PrecompileIntegrationTestSuite(t *testing.T) {
	create := testapp.ToEvmAppCreator[evm.MLDSA65PrecompileApp](integration.CreateEvmd, "evm.MLDSA65PrecompileApp")
	mldsa65.TestPrecompileIntegrationTestSuite(t, create)
}
