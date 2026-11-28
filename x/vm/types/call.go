package types

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
)

type CallType int

const (
	// RPC call type is used on requests to eth_estimateGas rpc API endpoint
	RPC CallType = iota + 1
	// Internal call type is used in case of smart contract methods calls
	Internal
)

// MaxPrecompileCalls is the maximum number of precompile
// calls within a transaction. We want to limit this because
// for each precompile tx we're creating a cached context
const MaxPrecompileCalls uint64 = 20

// precompileCallKey is the context key that marks the context of a stateful
// precompile call.
type precompileCallKey struct{}

// WithPrecompileCall marks ctx as the context of a stateful precompile call.
// Its gas meter is the call's own, limited to the gas that the EVM gave the
// precompile, and the precompile charges the EVM caller what that meter
// consumed. Every context derived from ctx carries the mark.
func WithPrecompileCall(ctx sdk.Context) sdk.Context {
	return ctx.WithValue(precompileCallKey{}, true)
}

// IsPrecompileCall reports whether ctx is, or derives from, the context of a
// stateful precompile call (see WithPrecompileCall).
func IsPrecompileCall(ctx sdk.Context) bool {
	marked, _ := ctx.Value(precompileCallKey{}).(bool)
	return marked
}
