package keeper

import (
	"math/big"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/xitcoin-xtc/pos-chain/server/config"
	evmtrace "github.com/xitcoin-xtc/pos-chain/trace"
	"github.com/xitcoin-xtc/pos-chain/x/vm/statedb"
	"github.com/xitcoin-xtc/pos-chain/x/vm/types"

	errorsmod "cosmossdk.io/errors"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// CallEVM performs a smart contract method call using given args.
// Note: if you call this from a precompile context, ensure that
// you use the existing stateDB.
func (k Keeper) CallEVM(ctx sdk.Context, stateDB *statedb.StateDB, abi abi.ABI, from, contract common.Address, commit, callFromPrecompile bool, gasCap *big.Int, method string, args ...interface{}) (_ *types.MsgEthereumTxResponse, err error) {
	ctx, span := ctx.StartSpan(tracer, "CallEVM", trace.WithAttributes(
		attribute.String("from", from.Hex()),
		attribute.String("contract", contract.Hex()),
		attribute.String("method", method),
		attribute.Bool("commit", commit),
	))
	defer func() { evmtrace.EndSpanErr(span, err) }()
	data, err := abi.Pack(method, args...)
	if err != nil {
		return nil, errorsmod.Wrap(
			types.ErrABIPack,
			errorsmod.Wrap(err, "failed to create transaction data").Error(),
		)
	}

	resp, err := k.CallEVMWithData(ctx, stateDB, from, &contract, data, commit, callFromPrecompile, gasCap)
	if err != nil {
		return resp, errorsmod.Wrapf(err, "contract call failed: method '%s', contract '%s'", method, contract)
	}
	return resp, nil
}

// CallEVMWithData performs a smart contract method call using contract data.
// Note: if you call this from a precompile context, ensure that
// you use the existing stateDB.
func (k Keeper) CallEVMWithData(ctx sdk.Context, stateDB *statedb.StateDB, from common.Address, contract *common.Address, data []byte, commit bool, callFromPrecompile bool, gasCap *big.Int) (_ *types.MsgEthereumTxResponse, err error) {
	contractAddr := ""
	if contract != nil {
		contractAddr = contract.Hex()
	}
	ctx, span := ctx.StartSpan(tracer, "CallEVMWithData", trace.WithAttributes(
		attribute.String("from", from.Hex()),
		attribute.String("contract", contractAddr),
		attribute.Bool("commit", commit),
		attribute.Int("data_size", len(data)),
	))
	defer func() { evmtrace.EndSpanErr(span, err) }()
	nonce, err := k.accountKeeper.GetSequence(ctx, from.Bytes())
	if err != nil {
		return nil, err
	}

	gasLimit := config.DefaultGasCap
	if gasCap != nil && gasCap.Sign() > 0 {
		if gasCap.BitLen() <= 64 {
			provided := gasCap.Uint64()
			if provided < gasLimit {
				gasLimit = provided
			}
		}
	}

	// Cap the gas limit of this internal EVM call by the gas remaining on the
	// transaction's Cosmos gas meter.
	if remaining := ctx.GasMeter().GasRemaining(); remaining < gasLimit {
		gasLimit = remaining
	}

	msg := core.Message{
		From:       from,
		To:         contract,
		Nonce:      nonce,
		Value:      big.NewInt(0),
		GasLimit:   gasLimit,
		GasPrice:   big.NewInt(0),
		GasTipCap:  big.NewInt(0),
		GasFeeCap:  big.NewInt(0),
		Data:       data,
		AccessList: ethtypes.AccessList{},
	}

	res, err := k.ApplyMessage(ctx, stateDB, msg, nil, commit, callFromPrecompile, true)
	if err != nil {
		return nil, err
	}

	// Inside a stateful precompile call, ctx carries the call's own gas
	// meter, limited to the gas that the EVM gave the precompile, and the
	// precompile charges the EVM caller what that meter consumed, even when
	// it fails (cmn.RunNativeAction). An internal call made there, with the
	// precompile's StateDB (callFromPrecompile) or with a StateDB of its own
	// (an ERC-20 balanceOf query), is charged the gas it used before refunds:
	//   - when it fails, instead of resetting the meter to its limit, which
	//     would make the precompile call consume all its gas, whereas the EVM
	//     hands the remaining gas of a reverted call back to the caller (an
	//     exceptional halt, out of gas or an invalid opcode, still uses all
	//     the gas the internal call was given);
	//   - when it succeeds, instead of the gas after refunds: the refund
	//     counter of the precompile's StateDB is the enclosing transaction's,
	//     so it holds the refunds the transaction earned before the call, and
	//     internal calls are refunded in full, so those refunds would pay for
	//     the call and then be refunded again at the end of the transaction.
	//     The refunds the call earns stay in that counter and are refunded
	//     once, with the transaction's. A query's own StateDB is discarded
	//     with its writes, so it earns no refund.
	// Elsewhere (a Cosmos transaction such as MsgConvertERC20) a failed
	// internal call consumes the whole gas limit of the transaction.
	inPrecompile := callFromPrecompile || types.IsPrecompileCall(ctx)

	if res.Failed() {
		if inPrecompile {
			ctx.GasMeter().ConsumeGas(res.MaxUsedGas, "apply evm message")
		} else {
			k.ResetGasMeterAndConsumeGas(ctx, ctx.GasMeter().Limit())
		}
		return res, errorsmod.Wrap(types.ErrVMExecution, res.VmError)
	}

	if inPrecompile {
		ctx.GasMeter().ConsumeGas(res.MaxUsedGas, "apply evm message")
	} else {
		ctx.GasMeter().ConsumeGas(res.GasUsed, "apply evm message")
	}

	return res, nil
}
