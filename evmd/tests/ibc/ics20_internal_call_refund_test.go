package ibc

// The ICS-20 precompile converts a native ERC-20 token before an IBC
// transfer, with an internal EVM call of the token's transfer that runs on
// the transaction's StateDB. The internal call is charged the gas it used
// before refunds: refunds that the transaction earned before the precompile
// call do not pay for it, and every refund is refunded once, at the end of
// the transaction. Before, a successful internal call was charged its gas
// after refunds, computed from the transaction's refund counter with the
// full refund of internal calls, and the same refunds were then refunded
// again at the end of the transaction.

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/require"

	"github.com/xitcoin-xtc/pos-chain/evmd"
	"github.com/xitcoin-xtc/pos-chain/evmd/tests/integration"
	"github.com/xitcoin-xtc/pos-chain/precompiles/ics20"
	testcontracts "github.com/xitcoin-xtc/pos-chain/precompiles/testutil/contracts"
	evmibctesting "github.com/xitcoin-xtc/pos-chain/testutil/ibc"
	testtx "github.com/xitcoin-xtc/pos-chain/testutil/tx"
	evmtypes "github.com/xitcoin-xtc/pos-chain/x/vm/types"

	transfertypes "github.com/lfdt-ibc/ibc-go/v11/modules/apps/transfer/types"
	clienttypes "github.com/lfdt-ibc/ibc-go/v11/modules/core/02-client/types"
)

// refundSlotGas is the refund of a storage slot written and cleared in the
// same transaction (EIP-2200 with EIP-3529: SSTORE_SET_GAS - WARM_STORAGE_READ_COST).
const refundSlotGas = 19_900

func TestICS20InternalCallsAreNotPaidByEarlierRefunds(t *testing.T) {
	coordinator := evmibctesting.NewCoordinator(t, 2, 0, integration.SetupEvmd)
	chainA := coordinator.GetChain(evmibctesting.GetEvmChainID(1))
	chainB := coordinator.GetChain(evmibctesting.GetEvmChainID(2))
	path := evmibctesting.NewTransferPath(chainA, chainB)
	path.Setup()
	app := chainA.App.(*evmd.EVMD)
	senderAcc := chainA.SenderAccounts[0]

	token := SetupNativeErc20(t, chainA, senderAcc)
	attackerContract, err := testcontracts.LoadPrecompileAttackerContract()
	require.NoError(t, err)
	_, deployTx, _, err := chainA.SendEvmTx(senderAcc, 0, common.Address{}, big.NewInt(0), attackerContract.Bin, 5_000_000)
	require.NoError(t, err)
	attacker := crypto.CreateAddress(token.Account, deployTx.AsTransaction().Nonce())
	// The attacker converts and sends its own tokens: give it all of them.
	transfer, err := token.ContractAbi.Pack("transfer", attacker, token.InitialBal)
	require.NoError(t, err)
	_, _, _, err = chainA.SendEvmTx(senderAcc, 0, token.ContractAddr, big.NewInt(0), transfer, 200_000)
	require.NoError(t, err)

	// One conversion of a tenth of the tokens: eight transfers keep every
	// balance at the same number of digits, so every conversion writes
	// values of the same size and costs the same gas.
	amount := new(big.Int).Div(token.InitialBal, big.NewInt(10))
	ics20Data, err := ics20.ABI.Pack(ics20.TransferMethod,
		transfertypes.PortID, path.EndpointA.ChannelID, token.Denom, amount, attacker,
		chainB.SenderAccount.GetAddress().String(), clienttypes.NewHeight(1, 1_000), uint64(0), "")
	require.NoError(t, err)
	ics20Address := common.HexToAddress(evmtypes.ICS20PrecompileAddress)

	// run sends refundsThenRepeatCall(slots, ICS-20, transfer, conversions),
	// after simulating the same transaction, and returns the response.
	run := func(slots, conversions int64, gasLimit uint64) *evmtypes.MsgEthereumTxResponse {
		t.Helper()
		input, err := attackerContract.ABI.Pack("refundsThenRepeatCall", big.NewInt(slots), ics20Address, ics20Data, big.NewInt(conversions))
		require.NoError(t, err)

		ctx := chainA.GetContext()
		msg, err := testtx.CreateEthTx(ctx, app, senderAcc.SenderPrivKey, attacker.Bytes(), big.NewInt(0), input, 0, gasLimit)
		require.NoError(t, err)
		tx, err := testtx.PrepareEthTx(app.GetTxConfig(), senderAcc.SenderPrivKey, msg)
		require.NoError(t, err)
		bz, err := app.GetTxConfig().TxEncoder()(tx)
		require.NoError(t, err)
		gasInfo, result, err := app.Simulate(bz)
		require.NoError(t, err)
		simulated, err := evmtypes.DecodeTxResponse(result.Data)
		require.NoError(t, err)
		require.Empty(t, simulated.VmError)

		txResult, _, delivered, err := chainA.SendEvmTx(senderAcc, 0, attacker, big.NewInt(0), input, gasLimit)
		require.NoError(t, err)
		require.Equal(t, delivered.MaxUsedGas, simulated.MaxUsedGas, "simulate and deliver disagree (%d slots, %d conversions)", slots, conversions)
		require.Equal(t, delivered.GasUsed, simulated.GasUsed, "simulate and deliver disagree (%d slots, %d conversions)", slots, conversions)
		require.Equal(t, uint64(txResult.GasUsed), gasInfo.GasUsed, "simulate and deliver disagree (%d slots, %d conversions)", slots, conversions) //nolint:gosec // G115: gas fits in int64
		return delivered
	}

	// The first conversion creates the escrow and supply entries.
	run(0, 1, 3_000_000)

	const slots = 2
	gas := map[[2]int64]*evmtypes.MsgEthereumTxResponse{}
	for _, slotCount := range []int64{0, slots} {
		for _, conversions := range []int64{1, 3} {
			// A gas limit close to the gas used, so that the minimum gas
			// charged (a share of the limit) does not hide the refund.
			gas[[2]int64{slotCount, conversions}] = run(slotCount, conversions, 400_000*uint64(conversions)) //nolint:gosec // G115: small constants
		}
	}
	perConversion := func(slotCount int64) uint64 {
		return (gas[[2]int64{slotCount, 3}].MaxUsedGas - gas[[2]int64{slotCount, 1}].MaxUsedGas) / 2
	}
	t.Logf("gas per conversion: %d without refunds, %d with %d gas of earlier refunds", perConversion(0), perConversion(slots), slots*refundSlotGas)
	require.Equal(t, perConversion(0), perConversion(slots), "earlier refunds paid for the internal calls")

	// The refunds of the transaction (only the cleared slots: the token
	// balances stay non-zero) are refunded once, within the EIP-3529 cap.
	for conversions := int64(1); conversions <= 3; conversions += 2 {
		res := gas[[2]int64{slots, conversions}]
		refund := min(uint64(slots*refundSlotGas), res.MaxUsedGas/5)
		require.Equal(t, res.MaxUsedGas-refund, res.GasUsed, "%d conversions: refund not applied exactly once", conversions)
	}
}
