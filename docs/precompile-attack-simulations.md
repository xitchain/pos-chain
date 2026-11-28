# Precompile attack simulations

`evmd/tests/integration/precompiles/attack` attacks every Cosmos precompile
of the application (staking, distribution, bank, bech32, p256, ICS-02,
ICS-20, gov, slashing, the native WERC20 precompile and a dynamic ERC-20
precompile) on a real `evmd` application built as release binaries build it
(executable governance proposals disabled). `go test -tags=test ./...` in
`evmd` replays the seed corpora and runs the contract attacks, so each known
attack stays a regression test. The nightly fuzzing workflow
(`.github/workflows/fuzz.yml`) explores the calldata targets further with a
time box per target and uploads any failing input as an artifact; it commits
nothing.

## Calldata targets

`Fuzz<Precompile>PrecompileCalldata` (one per precompile above). Each input
selects a call kind (CALL, STATICCALL, DELEGATECALL, CALLCODE), optional
value, a calldata (a selector of the precompile's ABI with arguments drawn
from addresses, strings and amounts that exist on the chain, raw argument
bytes, a truncated encoding, or arbitrary bytes) and a gas limit below, at
and above the base cost. The chain is frozen with a delegation, an unbonding
delegation, accrued rewards, a proposal in its voting period with votes, and
an IBC voucher balance; every input runs twice on a fresh cache of that
state, with the context an EVM transaction has after the ante handler.

| Property | Meaning |
| --- | --- |
| no panic | a precompile reverts or fails, it never panics (a panic aborts the whole transaction and cannot be caught) |
| base cost | the call consumes at least `RequiredGas(input)`; with less gas it fails with out-of-gas |
| failed call | a failed or reverted call leaves every persistent KV store byte-identical, Cosmos and EVM state alike |
| read-only call | STATICCALL, DELEGATECALL and CALLCODE (run read-only by the EVM) leave every store byte-identical, although the precompile has no account (the touch of its address is not written, EIP-161) |
| view method | a view method called without value leaves every store byte-identical, whatever the call kind |
| value | value sent to a method that is not payable never stays with the precompile |
| determinism | the same input gives the same output, gas, error and state |

`TestPrecompileTransactionMethodsMatchTheABI` checks that each precompile's
`IsTransaction` names exactly the methods its ABI declares state-changing.

## Contract attacks

The contracts are in `precompiles/testutil/contracts` (`PrecompileAttacker`,
`StakingSelfDestructor`, `StakingSelfDestructorFactory`, `GasBurningERC20`,
`AccountToucher`);
each attack runs through signed transactions included in committed blocks,
and checks that the EVM and the bank agree on balances, that the supply
equals the sum of balances, and that the staking pools hold exactly the
tokens they back.

| Test | Attack |
| --- | --- |
| `TestRevertAfterPrecompileCallLeavesNoTrace` | delegate (and send native value), then revert, uncaught and caught: nothing persists but the delegation outside the reverted frames |
| `TestReentrantFramesKeepCosmosAndEVMStateInSync` | six re-entrant frames, each delegating and sending value, with reverts chosen by a mask: exactly the frames whose ancestry did not revert persist |
| `TestPrecompileCallLimitCannotBeBypassed` | GHSA-wm4f-qpxp-rch4: 19 and 20 calls before a delegation, 20 calls in reverted frames, 261 and 515 attempts: the limit of 20 holds and the counter never wraps |
| `TestSelfDestructWithStakingPositionsFails` | GHSA-c6xv-pppp-rjw6: a CREATE2 contract that delegates or unbonds and self-destructs in the same transaction is refused; no staking claim outlives its account |
| `TestViewCallsDoNotChangeCosmosState` | a transaction made of view calls (gov tally, distribution rewards), and a direct tally call, deletes no vote and increments no validator period |
| `TestInternalCallGasIsCappedAndCharged` | GHSA-p8x8-4gg6-prcc: a registered token whose `transfer` burns gas and then makes the StateDB commit fail: the gas is charged, and the internal call never gets more gas than the transaction has |
| `TestFailingPrecompileCallLoopIsChargedPerCall` | a contract repeats a failing delegation (above its balance, on top of an existing delegation) 1, 10 and 19 times: each failed call is charged the native gas it consumed, so the transaction gas grows linearly, by about 73,000 gas per call |
| `TestFailingPrecompileCallsSimulateAsDelivered` | failing undelegations and failing queries in a loop: simulating the transaction reports exactly the gas that its execution in a block uses |
| `TestFailingInternalERC20CallChargesOnlyTheGasUsed` | an ICS-20 transfer of a native ERC-20 token whose conversion fails in the token's `transfer`, or in the `balanceOf` query of a non-standard token (`RevertingBalanceERC20`), both internal EVM calls made by the precompile: the failed call is charged the gas it used, not all the gas it was given; refunds earned earlier in the transaction do not pay for it; a contract can carry on after each failure; simulate and deliver agree |
| `TestTouchedEmptyAccountsAreNotWritten` | `AccountToucher` STATICCALLs 50 fresh addresses and three precompiles: no account is created (EIP-161); a transaction that touches addresses and funds a recipient creates only the recipient's account; an existing empty account is kept; a CREATE2 address touched while empty, then funded, then deployed keeps its account number and funds |

The direct-call tests check the same properties without a contract:
`TestPrecompileCallKeepsTheGasItConsumed` (the gas charged equals the gas
the native action consumed, on success and on failure, including reads on a
query context), `TestFailingPrecompileCallsAreCharged` (failing staking,
distribution and gov calls are charged their native gas; the flat-priced
ERC-20 precompiles, WERC20 included, cost `RequiredGas`, failed or not) and
`TestQueryContextDiscardsEvents` (a query that moved coins leaves no
`coin_spent` or `coin_received` event behind, so no EVM balance moves).

## Findings fixed with these simulations

| Finding | Fix |
| --- | --- |
| gov `getTallyResult` on a proposal in its voting period deleted the votes it counted; distribution `delegationRewards` and `delegationTotalRewards` incremented validator periods, even from a STATICCALL | every precompile query runs on a context whose writes are reverted (`cmn.QueryContext`) |
| ICS-02 `updateClient` with an empty client message panicked | rejected with `ErrInvalidHeader` |
| value sent to a non-payable WERC20 method stayed at the WERC20 address | rejected with `ErrCannotReceiveFunds` |
| a DELEGATECALL with empty calldata to any stateful precompile, and any DELEGATECALL to an ERC-20 precompile, panicked on the nil call value | `cmn.CallValue` treats it as zero |
| a failed precompile call was not charged the native gas it consumed (a failing staking delegation: 59,815 gas of work, 7,880 charged), so a contract could repeat it up to 20 times per transaction at about an eighth of its cost | `RunNativeAction` charges the consumed gas before reverting |
| an account that an EVM call only touched was written as a new, empty auth account (53 touched addresses: 53 accounts, about 3,100 gas each) | the StateDB does not write an account that it created and that stays empty, without storage (EIP-161) |
| `cmn.QueryContext` reverted the writes of a query but kept its events, which the `BalanceHandler` turns into EVM balance changes | the events are restored with the writes |
| a failed internal EVM call made by a precompile (the token `transfer` or `balanceOf` of an ICS-20 transfer of a native ERC-20) reset the precompile's gas meter to its limit, so the precompile call consumed all its gas (2,000,000 of a 2,000,000 gas limit; after: 175,741 and 114,226) | `RunNativeAction` marks its context, and `CallEVMWithData` charges an internal call made on a marked context the gas it used, before refunds |
| a successful internal EVM call made by a precompile was charged its gas after refunds, computed from the transaction's refund counter: refunds earned earlier in the transaction paid for it and were refunded again at the end of the transaction (25,023 gas off each ICS-20 conversion with 39,800 gas of earlier refunds) | the same: the gas before refunds; the refunds are left to the end of the transaction (`TestICS20InternalCallsAreNotPaidByEarlierRefunds` in `evmd/tests/ibc`) |

All of these change transaction outcomes or gas and ship with the
`xitcoin-security-hardening-v2` upgrade.

## Running locally

```bash
cd evmd
go test -tags=test ./tests/integration/precompiles/attack/                # seeds and contract attacks
go test -tags=test -run='^$' -fuzz='^FuzzGovPrecompileCalldata$' \
  -fuzztime=5m -fuzzminimizetime=20s ./tests/integration/precompiles/attack/  # one target
```

A failing input is written to `testdata/fuzz/<Target>/` in the package
directory. Reproduce it with `go test -tags=test -run='<Target>/<file>'`, fix
the code (never the property), and add the input to the target's seeds.
Solidity sources are compiled with `make contracts-compile` (solc 0.8.20,
optimizer 100 runs, via IR).
