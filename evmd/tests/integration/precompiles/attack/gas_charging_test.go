package attack

// A failed precompile call keeps the gas its native work consumed, like any
// EVM call that reverts: the EVM hands only the remaining gas back to the
// caller. Before, the native gas was charged only on success, so a failing
// call did its Cosmos work for free, as many times per transaction as the
// precompile call limit allows.

import (
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	abcitypes "github.com/cometbft/cometbft/abci/types"

	cmn "github.com/xitcoin-xtc/pos-chain/precompiles/common"
	distprecompile "github.com/xitcoin-xtc/pos-chain/precompiles/distribution"
	govprecompile "github.com/xitcoin-xtc/pos-chain/precompiles/gov"
	stakingprecompile "github.com/xitcoin-xtc/pos-chain/precompiles/staking"
	testcontracts "github.com/xitcoin-xtc/pos-chain/precompiles/testutil/contracts"
	"github.com/xitcoin-xtc/pos-chain/precompiles/werc20"
	evmfactory "github.com/xitcoin-xtc/pos-chain/testutil/integration/evm/factory"
	testutiltypes "github.com/xitcoin-xtc/pos-chain/testutil/types"
	"github.com/xitcoin-xtc/pos-chain/x/vm/statedb"
	evmtypes "github.com/xitcoin-xtc/pos-chain/x/vm/types"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// directCallGas is the gas of the transaction context of newEVM and of the
// calls made in it.
const directCallGas = 2_000_000

// newEVM returns an EVM on a fresh cache of the frozen chain state, in the
// context of an EVM transaction with directCallGas after the ante handler
// (see execute).
func (h *calldataHarness) newEVM(t *testing.T, caller common.Address) *vm.EVM {
	t.Helper()
	const gas = directCallGas
	ctx, _ := h.base.CacheContext()
	ctx = ctx.WithGasMeter(evmtypes.NewInfiniteGasMeterWithLimit(gas)).
		WithKVGasConfig(storetypes.GasConfig{}).
		WithTransientKVGasConfig(storetypes.GasConfig{}).
		WithEventManager(sdk.NewEventManager())
	stateDB := statedb.New(ctx, h.app.EVMKeeper, statedb.NewEmptyTxConfig())
	cfg, err := h.app.EVMKeeper.EVMConfig(ctx, ctx.BlockHeader().ProposerAddress)
	require.NoError(t, err)
	msg := core.Message{
		From: caller, GasLimit: gas, Value: new(big.Int),
		GasPrice: new(big.Int), GasFeeCap: new(big.Int), GasTipCap: new(big.Int),
	}
	return h.app.EVMKeeper.NewEVM(ctx, msg, cfg, nil, stateDB)
}

// RunNativeAction charges exactly the gas that the native action consumed,
// whether the action succeeds or fails, including the reads made on a
// query context whose writes are reverted.
func TestPrecompileCallKeepsTheGasItConsumed(t *testing.T) {
	h := sharedCalldataHarness(t)
	caller := h.users[1].addr
	p := cmn.Precompile{
		KvGasConfig:          storetypes.KVGasConfig(),
		TransientKVGasConfig: storetypes.TransientGasConfig(),
		ContractAddress:      common.HexToAddress("0x0000000000000000000000000000000000000c0d"),
	}
	failure := errors.New("the action failed")
	// readAndWrite reads and writes every KV store, as keeper code does
	// before it fails.
	readAndWrite := func(ctx sdk.Context) {
		for _, key := range h.keys {
			store := ctx.KVStore(key)
			iterator := store.Iterator(nil, nil)
			for i := 0; iterator.Valid() && i < 3; i++ {
				iterator.Next()
			}
			iterator.Close()
			store.Set([]byte("gas-charging-test"), []byte{1})
		}
	}
	const supplied = directCallGas

	for _, tc := range []struct {
		name    string
		action  func(ctx sdk.Context) ([]byte, error)
		wantErr error
	}{
		{"flat gas, success", func(ctx sdk.Context) ([]byte, error) {
			ctx.GasMeter().ConsumeGas(58_759, "test")
			return nil, nil
		}, nil},
		{"flat gas, failure", func(ctx sdk.Context) ([]byte, error) {
			ctx.GasMeter().ConsumeGas(58_759, "test")
			return nil, failure
		}, vm.ErrExecutionReverted},
		{"store reads and writes, failure", func(ctx sdk.Context) ([]byte, error) {
			readAndWrite(ctx)
			return nil, failure
		}, vm.ErrExecutionReverted},
		{"query context, failure", func(ctx sdk.Context) ([]byte, error) {
			ctx, discardWrites := cmn.QueryContext(ctx)
			defer discardWrites()
			readAndWrite(ctx)
			return nil, failure
		}, vm.ErrExecutionReverted},
		{"query context, success", func(ctx sdk.Context) ([]byte, error) {
			ctx, discardWrites := cmn.QueryContext(ctx)
			defer discardWrites()
			readAndWrite(ctx)
			return []byte{1}, nil
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evm := h.newEVM(t, caller)
			contract := vm.NewPrecompile(caller, p.Address(), new(uint256.Int), supplied)
			var consumed uint64
			_, err := p.RunNativeAction(evm, contract, func(ctx sdk.Context) ([]byte, error) {
				before := ctx.GasMeter().GasConsumed()
				defer func() { consumed = ctx.GasMeter().GasConsumed() - before }()
				return tc.action(ctx)
			})
			if tc.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.wantErr)
			}
			require.NotZero(t, consumed)
			require.Equal(t, uint64(supplied)-consumed, contract.Gas, "charged %d gas, the action consumed %d", supplied-contract.Gas, consumed)
		})
	}

	t.Run("more gas than supplied", func(t *testing.T) {
		evm := h.newEVM(t, caller)
		contract := vm.NewPrecompile(caller, p.Address(), new(uint256.Int), supplied)
		_, err := p.RunNativeAction(evm, contract, func(ctx sdk.Context) ([]byte, error) {
			ctx.GasMeter().ConsumeGas(supplied+1, "test")
			return nil, failure
		})
		require.ErrorIs(t, err, vm.ErrOutOfGas)
	})
}

// Failing calls of the real precompiles, made directly from an account on
// the frozen chain: each reverts and is charged its base cost plus the
// native gas it consumed. The staking delegation is the reviewer's case: a
// delegation above the balance on top of an existing delegation.
func TestFailingPrecompileCallsAreCharged(t *testing.T) {
	h := sharedCalldataHarness(t)
	ctx := h.base.WithGasMeter(storetypes.NewInfiniteGasMeter())
	delegator := h.users[0] // holds a delegation and an unbonding delegation
	// Twice the balance: adding to the existing delegation first withdraws
	// its rewards into the account, so the balance alone plus one would be
	// covered.
	balance := h.app.BankKeeper.GetBalance(ctx, delegator.acc, h.bondDenom(t)).Amount.BigInt()
	aboveBalance := new(big.Int).Mul(balance, big.NewInt(2))
	validator := h.net.GetValidators()[0].OperatorAddress

	pack := func(contractABI abi.ABI, method string, args ...interface{}) []byte {
		input, err := contractABI.Pack(method, args...)
		require.NoError(t, err)
		return input
	}
	for _, tc := range []struct {
		name   string
		target precompileTarget
		caller testKey
		input  []byte
		// minNative is a lower bound of the native gas of the failing call
		// (store reads and keeper logic), well below what it consumes. The
		// ERC-20 precompiles, WERC20 included, use flat costs and no KV
		// gas: their calls cost RequiredGas, failed or not.
		minNative uint64
	}{
		{
			"staking delegate above the balance", stakingTarget, delegator,
			pack(stakingprecompile.ABI, stakingprecompile.DelegateMethod, delegator.addr, validator, aboveBalance), 20_000,
		},
		{
			"staking undelegate above the delegation", stakingTarget, delegator,
			pack(stakingprecompile.ABI, stakingprecompile.UndelegateMethod, delegator.addr, validator, aboveBalance), 2_000,
		},
		{
			"distribution withdrawal without a delegation", distributionTarget, h.users[1],
			pack(distprecompile.ABI, distprecompile.WithdrawDelegatorRewardMethod, h.users[1].addr, validator), 1_000,
		},
		{
			"gov query of a missing proposal", govTarget, delegator,
			pack(govprecompile.ABI, govprecompile.GetProposalMethod, uint64(999)), 1_000,
		},
		{
			"WERC20 withdraw above the balance", werc20Target, delegator,
			pack(werc20.ABI, werc20.WithdrawMethod, aboveBalance), 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const supplied = directCallGas
			base := h.requiredGas(tc.target, tc.input)
			run := func() (uint64, []byte) {
				evm := h.newEVM(t, tc.caller.addr)
				ret, leftOver, err := evm.Call(tc.caller.addr, tc.target.address, tc.input, supplied, new(uint256.Int))
				require.ErrorIs(t, err, vm.ErrExecutionReverted, "the call must fail")
				return supplied - leftOver, ret
			}
			used, revert := run()
			t.Logf("%s: %d gas used, base cost %d, native gas charged %d", tc.target.name, used, base, used-base)
			require.GreaterOrEqual(t, used, base+tc.minNative,
				"the native gas of the failing call was not charged (used %d, base %d)", used, base)
			if tc.minNative == 0 {
				require.Equal(t, base, used, "a flat-priced precompile call costs its base cost")
			}
			again, revertAgain := run()
			require.Equal(t, used, again, "non-deterministic gas")
			require.Equal(t, revert, revertAgain)
		})
	}
}

// attackerChain is a chain with a PrecompileAttacker funded with 10 XTC and
// holding a delegation to the first validator.
func attackerChain(t *testing.T) (c *chain, attacker common.Address, attackerABI evmtypes.CompiledContract, validator string) {
	t.Helper()
	c = newChain(t)
	attackerABI = loadContract(t, testcontracts.LoadPrecompileAttackerContract)
	attacker = c.deploy(t, c.users[0], attackerABI, new(big.Int).Mul(big.NewInt(10), oneXTC))
	validator = c.net.GetValidators()[0].OperatorAddress
	_, err := c.send(t, c.users[0], attacker, attackerABI.ABI, nil, 1_000_000, "reenter",
		big.NewInt(0), big.NewInt(0), c.users[2].addr, validator, big.NewInt(1e15))
	require.NoError(t, err)
	require.False(t, c.delegatedTokens(t, attacker, validator).IsZero())
	return c, attacker, attackerABI, validator
}

// repeatCallTx is a signed call of PrecompileAttacker.repeatCall.
func (c *chain) repeatCallTx(t *testing.T, attacker common.Address, attackerABI evmtypes.CompiledContract, target common.Address, data []byte, attempts int64) []byte {
	t.Helper()
	input, err := evmfactory.GenerateContractCallArgs(testutiltypes.CallArgs{
		ContractABI: attackerABI.ABI, MethodName: "repeatCall",
		Args: []interface{}{target, data, big.NewInt(attempts)},
	})
	require.NoError(t, err)
	tx, err := c.factory.GenerateSignedEthTx(c.users[0].priv, evmtypes.EvmTxArgs{To: &attacker, GasLimit: 25_000_000, Input: input})
	require.NoError(t, err)
	bz, err := c.app.GetTxConfig().TxEncoder()(tx)
	require.NoError(t, err)
	return bz
}

// deliverRepeatCall includes a repeatCall transaction in a block, checks
// that every attempt failed and returns the EVM gas the transaction
// consumed (before refunds, without the minimum gas multiplier).
func (c *chain) deliverRepeatCall(t *testing.T, attackerABI evmtypes.CompiledContract, bz []byte, attempts int64) (abcitypes.ExecTxResult, *evmtypes.MsgEthereumTxResponse) {
	t.Helper()
	block, err := c.net.NextBlockWithTxs(bz)
	require.NoError(t, err)
	require.Len(t, block.TxResults, 1)
	delivered := *block.TxResults[0]
	require.Zero(t, delivered.Code, delivered.Log)
	res, err := evmtypes.DecodeTxResponse(delivered.Data)
	require.NoError(t, err)
	require.False(t, res.Failed(), res.VmError)
	out, err := attackerABI.ABI.Unpack("repeatCall", res.Ret)
	require.NoError(t, err)
	require.Equal(t, big.NewInt(attempts), out[0], "every attempt must fail")
	return delivered, res
}

// A contract that repeats a failing precompile call in a loop pays for each
// call: the gas of the transaction grows with the number of failing calls
// by the native gas of one call per call. Before, each failing delegation
// above the balance cost only its base cost and the CALL, and the
// per-transaction limit of 20 precompile calls bounded the amplification.
func TestFailingPrecompileCallLoopIsChargedPerCall(t *testing.T) {
	c, attacker, attackerABI, validator := attackerChain(t)
	delegate, err := stakingprecompile.ABI.Pack(stakingprecompile.DelegateMethod, attacker, validator, new(big.Int).Mul(big.NewInt(1000), oneXTC))
	require.NoError(t, err)

	gasOf := map[int64]uint64{}
	for _, attempts := range []int64{1, 10, 19} {
		_, res := c.deliverRepeatCall(t, attackerABI, c.repeatCallTx(t, attacker, attackerABI, stakingTarget.address, delegate, attempts), attempts)
		gasOf[attempts] = res.MaxUsedGas
		t.Logf("%2d failing delegations: %d gas", attempts, res.MaxUsedGas)
	}
	c.requireInvariants(t, attacker)

	perCall := (gasOf[19] - gasOf[1]) / 18
	t.Logf("gas per failing delegation: %d", perCall)
	// The base cost, the CALL and the loop cost about 10,000 gas per
	// attempt; the native work of the staking module adds tens of
	// thousands more.
	require.GreaterOrEqual(t, perCall, uint64(35_000), "failing calls are not charged their native gas")
	// Linear in the number of calls: the first nine extra calls cost half
	// of the eighteen (within 2%).
	require.InEpsilon(t, float64(gasOf[19]-gasOf[1])/2, float64(gasOf[10]-gasOf[1]), 0.02)
}

// Simulating a transaction whose failing precompile calls are charged
// reports exactly the gas that executing it in a block uses. The failing
// calls read only state that the next block's begin-blockers do not change
// (an undelegation above the delegation, a missing proposal), so the
// simulation on the committed state and the execution in the next block
// see the same state.
func TestFailingPrecompileCallsSimulateAsDelivered(t *testing.T) {
	c, attacker, attackerABI, validator := attackerChain(t)
	undelegate, err := stakingprecompile.ABI.Pack(stakingprecompile.UndelegateMethod, attacker, validator, new(big.Int).Mul(big.NewInt(1000), oneXTC))
	require.NoError(t, err)
	missingProposal, err := govprecompile.ABI.Pack(govprecompile.GetProposalMethod, uint64(999))
	require.NoError(t, err)

	for _, tc := range []struct {
		name   string
		target common.Address
		data   []byte
	}{
		{"undelegations above the delegation", stakingTarget.address, undelegate},
		{"queries of a missing proposal", govTarget.address, missingProposal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gasOf := map[int64]uint64{}
			for _, attempts := range []int64{1, 19} {
				bz := c.repeatCallTx(t, attacker, attackerABI, tc.target, tc.data, attempts)
				simulated, err := c.net.Simulate(bz)
				require.NoError(t, err)
				simulatedRes, err := evmtypes.DecodeTxResponse(simulated.Result.Data)
				require.NoError(t, err)

				delivered, deliveredRes := c.deliverRepeatCall(t, attackerABI, bz, attempts)
				require.Equal(t, deliveredRes.MaxUsedGas, simulatedRes.MaxUsedGas, "%d attempts", attempts)
				require.Equal(t, deliveredRes.GasUsed, simulatedRes.GasUsed, "%d attempts", attempts)
				require.Equal(t, uint64(delivered.GasUsed), simulated.GasInfo.GasUsed, "%d attempts", attempts) //nolint:gosec // G115: gas fits in int64
				gasOf[attempts] = deliveredRes.MaxUsedGas
			}
			t.Logf("%s: 1 attempt %d gas, 19 attempts %d gas, %d per attempt", tc.name, gasOf[1], gasOf[19], (gasOf[19]-gasOf[1])/18)
		})
	}
	c.requireInvariants(t, attacker)
}
