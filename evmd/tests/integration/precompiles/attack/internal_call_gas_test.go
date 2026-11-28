package attack

// An ICS-20 transfer of a native ERC-20 token converts the sender's tokens
// first, with internal EVM calls made from the precompile (x/erc20
// ConvertERC20IntoCoinsForNativeToken): `balanceOf` queries and the token's
// `transfer`. When an internal call fails, the precompile call fails and
// keeps only the gas it consumed, internal call included. Before,
// CallEVMWithData reset the precompile's gas meter to its limit, so the
// failed call consumed all the gas the EVM had given the precompile.

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"github.com/xitcoin-xtc/pos-chain/contracts"
	ics20precompile "github.com/xitcoin-xtc/pos-chain/precompiles/ics20"
	testcontracts "github.com/xitcoin-xtc/pos-chain/precompiles/testutil/contracts"
	testconstants "github.com/xitcoin-xtc/pos-chain/testutil/constants"
	erc20types "github.com/xitcoin-xtc/pos-chain/x/erc20/types"
	"github.com/xitcoin-xtc/pos-chain/x/vm/statedb"
	evmtypes "github.com/xitcoin-xtc/pos-chain/x/vm/types"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// ics20TransferInput encodes an ICS-20 precompile transfer of amount of the
// native ERC-20 token, from sender, over an IBC v2 client: the transfer
// converts the tokens before it looks the client up, so no client is needed
// for a conversion that fails.
func ics20TransferInput(t *testing.T, token, sender common.Address, amount *big.Int) []byte {
	t.Helper()
	input, err := ics20precompile.ABI.Pack(ics20precompile.TransferMethod,
		"transfer", "07-tendermint-0", erc20types.CreateDenom(token.Hex()), amount, sender, "receiver",
		struct {
			RevisionNumber uint64
			RevisionHeight uint64
		}{0, 0}, uint64(4_000_000_000_000_000_000), "")
	require.NoError(t, err)
	return input
}

func TestFailingInternalERC20CallChargesOnlyTheGasUsed(t *testing.T) {
	erc20Genesis := erc20types.DefaultGenesisState()
	erc20Genesis.Params.PermissionlessRegistration = true
	erc20Genesis.TokenPairs = testconstants.ExampleTokenPairs
	erc20Genesis.NativePrecompiles = []string{testconstants.WEVMOSContractMainnet}
	c := newChain(t, map[string]interface{}{erc20types.ModuleName: erc20Genesis})

	// A native ERC-20 token pair. Nobody holds the token, so the internal
	// `transfer` of every conversion reverts.
	token := c.deploy(t, c.users[0], contracts.ERC20MinterBurnerDecimalsContract, nil, "Token", "TKN", uint8(18))
	c.commitCosmosTx(t, c.users[0], &erc20types.MsgRegisterERC20{Signer: c.users[0].acc.String(), Erc20Addresses: []string{token.Hex()}})
	ics20 := common.HexToAddress(evmtypes.ICS20PrecompileAddress)
	const gasLimit = 2_000_000

	// simulateAndDeliver simulates the signed transaction, includes it in a
	// block, checks that both report the same gas and returns the delivered
	// response.
	simulateAndDeliver := func(t *testing.T, key testKey, to common.Address, input []byte) *evmtypes.MsgEthereumTxResponse {
		t.Helper()
		tx, err := c.factory.GenerateSignedEthTx(key.priv, evmtypes.EvmTxArgs{To: &to, GasLimit: gasLimit, Input: input})
		require.NoError(t, err)
		bz, err := c.app.GetTxConfig().TxEncoder()(tx)
		require.NoError(t, err)
		simulated, err := c.net.Simulate(bz)
		require.NoError(t, err)
		simulatedRes, err := evmtypes.DecodeTxResponse(simulated.Result.Data)
		require.NoError(t, err)

		block, err := c.net.NextBlockWithTxs(bz)
		require.NoError(t, err)
		require.Len(t, block.TxResults, 1)
		delivered := block.TxResults[0]
		require.Zero(t, delivered.Code, delivered.Log)
		res, err := evmtypes.DecodeTxResponse(delivered.Data)
		require.NoError(t, err)

		require.Equal(t, res.MaxUsedGas, simulatedRes.MaxUsedGas, "simulate and deliver disagree")
		require.Equal(t, res.GasUsed, simulatedRes.GasUsed, "simulate and deliver disagree")
		require.Equal(t, res.VmError, simulatedRes.VmError)
		require.Equal(t, uint64(delivered.GasUsed), simulated.GasInfo.GasUsed, "simulate and deliver disagree") //nolint:gosec // G115: gas fits in int64
		return res
	}

	t.Run("a transaction calling the precompile directly", func(t *testing.T) {
		sender := c.users[1]
		res := simulateAndDeliver(t, sender, ics20, ics20TransferInput(t, token, sender.addr, big.NewInt(1)))
		require.Equal(t, "execution reverted", res.VmError, "the conversion must fail")
		reason, err := abi.UnpackRevert(res.Ret)
		require.NoError(t, err)
		require.Contains(t, reason, evmtypes.ErrVMExecution.Error(), "the internal ERC-20 call must be what fails")
		t.Logf("failed ICS-20 transfer of a native ERC-20: %d of %d gas used", res.MaxUsedGas, gasLimit)
		// The precompile's base cost, the token-balance query and the
		// reverted transfer cost far less than the gas limit; before, the
		// failed call consumed all the gas the precompile was given.
		require.Less(t, res.MaxUsedGas, uint64(gasLimit/4), "the failed internal call consumed the forwarded gas")
		require.Greater(t, res.MaxUsedGas, uint64(2*21_000), "the internal calls were not charged")
	})

	t.Run("a token whose balanceOf reverts", func(t *testing.T) {
		// x/erc20 queries the token balance of its module account with
		// CallEVM (not callFromPrecompile) before the transfer. The query
		// runs on the precompile's context, so it too is charged the gas it
		// used when it reverts, not all the gas the precompile was given.
		reverting := c.deploy(t, c.users[0], loadContract(t, testcontracts.LoadRevertingBalanceERC20Contract), nil)
		c.commitCosmosTx(t, c.users[0], &erc20types.MsgRegisterERC20{Signer: c.users[0].acc.String(), Erc20Addresses: []string{reverting.Hex()}})
		sender := c.users[1]
		res := simulateAndDeliver(t, sender, ics20, ics20TransferInput(t, reverting, sender.addr, big.NewInt(1)))
		require.Equal(t, "execution reverted", res.VmError, "the conversion must fail")
		reason, err := abi.UnpackRevert(res.Ret)
		require.NoError(t, err)
		require.Contains(t, reason, "failed to retrieve balance", "the balanceOf query must be what fails")
		t.Logf("failed ICS-20 transfer of a token whose balanceOf reverts: %d of %d gas used", res.MaxUsedGas, gasLimit)
		require.Less(t, res.MaxUsedGas, uint64(gasLimit/4), "the failed query consumed the forwarded gas")
	})

	t.Run("refunds earned before the call do not pay for it", func(t *testing.T) {
		// The internal call runs on the transaction's StateDB, whose refund
		// counter holds the refunds the transaction earned so far, and
		// internal calls are refunded in full: charging the failed call its
		// gas after refunds would let earlier refunds pay for it.
		sender := c.users[1]
		input := ics20TransferInput(t, token, sender.addr, big.NewInt(1))
		run := func(refund uint64) uint64 {
			ctx, _ := c.net.GetContext().CacheContext()
			ctx = ctx.WithGasMeter(evmtypes.NewInfiniteGasMeterWithLimit(gasLimit)).
				WithKVGasConfig(storetypes.GasConfig{}).
				WithTransientKVGasConfig(storetypes.GasConfig{}).
				WithEventManager(sdk.NewEventManager())
			stateDB := statedb.New(ctx, c.app.EVMKeeper, statedb.NewEmptyTxConfig())
			stateDB.AddRefund(refund)
			cfg, err := c.app.EVMKeeper.EVMConfig(ctx, ctx.BlockHeader().ProposerAddress)
			require.NoError(t, err)
			msg := core.Message{
				From: sender.addr, GasLimit: gasLimit, Value: new(big.Int),
				GasPrice: new(big.Int), GasFeeCap: new(big.Int), GasTipCap: new(big.Int),
			}
			evm := c.app.EVMKeeper.NewEVM(ctx, msg, cfg, nil, stateDB)
			_, leftOver, err := evm.Call(sender.addr, ics20, input, gasLimit, new(uint256.Int))
			require.ErrorIs(t, err, vm.ErrExecutionReverted)
			return gasLimit - leftOver
		}
		without, with := run(0), run(10_000_000)
		t.Logf("failed ICS-20 transfer: %d gas, %d with 10,000,000 gas of earlier refunds", without, with)
		require.Equal(t, without, with, "earlier refunds paid for the failed internal call")
	})

	t.Run("a contract carries on after each failed call", func(t *testing.T) {
		attackerABI := loadContract(t, testcontracts.LoadPrecompileAttackerContract)
		attacker := c.deploy(t, c.users[0], attackerABI, big.NewInt(0))
		input := ics20TransferInput(t, token, attacker, big.NewInt(1))
		gasOf := map[int64]uint64{}
		for _, attempts := range []int64{1, 5} {
			call, err := attackerABI.ABI.Pack("repeatCall", ics20, input, big.NewInt(attempts))
			require.NoError(t, err)
			res := simulateAndDeliver(t, c.users[0], attacker, call)
			require.False(t, res.Failed(), "the transaction ran out of gas: %s", res.VmError)
			out, err := attackerABI.ABI.Unpack("repeatCall", res.Ret)
			require.NoError(t, err)
			require.Equal(t, big.NewInt(attempts), out[0], "every conversion must fail")
			gasOf[attempts] = res.MaxUsedGas
		}
		perCall := (gasOf[5] - gasOf[1]) / 4
		t.Logf("failed ICS-20 transfers from a contract: 1 call %d gas, 5 calls %d gas, %d per call", gasOf[1], gasOf[5], perCall)
		require.Less(t, perCall, uint64(gasLimit/8), "a failed call consumed the gas it was given")
	})
}
