package attack

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	cmn "github.com/xitcoin-xtc/pos-chain/precompiles/common"
	"github.com/xitcoin-xtc/pos-chain/x/vm/statedb"

	sdkmath "cosmossdk.io/math"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// A query run on QueryContext discards its events with its writes. The
// BalanceHandler of a precompile turns the coin_spent and coin_received
// events emitted during a call into StateDB balance changes; an event left
// behind by a query whose bank writes were reverted would move EVM balances
// that the bank never moved, and the StateDB commit would then write them
// to the bank. No query moves coins today; this keeps a future one from
// desynchronizing the EVM and the bank.
func TestQueryContextDiscardsEvents(t *testing.T) {
	h := sharedCalldataHarness(t)
	from, to := h.users[1], h.users[2]
	p := cmn.Precompile{
		KvGasConfig:           storetypes.KVGasConfig(),
		TransientKVGasConfig:  storetypes.TransientGasConfig(),
		ContractAddress:       common.HexToAddress("0x0000000000000000000000000000000000000c0e"),
		BalanceHandlerFactory: cmn.NewBalanceHandlerFactory(h.app.BankKeeper),
	}
	const supplied = directCallGas
	evm := h.newEVM(t, from.addr)
	stateDB, ok := evm.StateDB.(*statedb.StateDB)
	require.True(t, ok)
	fromBefore, toBefore := stateDB.GetBalance(from.addr).Clone(), stateDB.GetBalance(to.addr).Clone()
	amount := sdk.NewCoins(sdk.NewCoin(h.bondDenom(t), sdkmath.NewInt(1e18)))

	contract := vm.NewPrecompile(from.addr, p.Address(), new(uint256.Int), supplied)
	var emitted, kept int
	_, err := p.RunNativeAction(evm, contract, func(ctx sdk.Context) ([]byte, error) {
		eventsBefore := len(ctx.EventManager().Events())
		queryCtx, discardWrites := cmn.QueryContext(ctx)
		defer func() { kept = len(ctx.EventManager().Events()) - eventsBefore }()
		defer discardWrites()
		// A query that moves coins: the bank emits coin_spent and
		// coin_received.
		if err := h.app.BankKeeper.SendCoins(queryCtx, from.acc, to.acc, amount); err != nil {
			return nil, err
		}
		emitted = len(queryCtx.EventManager().Events()) - eventsBefore
		return nil, nil
	})
	require.NoError(t, err)
	require.NotZero(t, emitted, "the bank emitted no event")
	require.Equal(t, fromBefore, stateDB.GetBalance(from.addr), "the EVM balance of the sender moved")
	require.Equal(t, toBefore, stateDB.GetBalance(to.addr), "the EVM balance of the recipient moved")
	require.Zero(t, kept, "the events of the query were kept")

	require.NoError(t, stateDB.Commit())
	ctx := stateDB.GetContext().WithGasMeter(storetypes.NewInfiniteGasMeter())
	for _, key := range []testKey{from, to} {
		require.Equal(t,
			h.app.BankKeeper.GetBalance(h.base.WithGasMeter(storetypes.NewInfiniteGasMeter()), key.acc, h.bondDenom(t)).String(),
			h.app.BankKeeper.GetBalance(ctx, key.acc, h.bondDenom(t)).String(),
			"the bank balance of %s changed", key.addr)
	}
}
