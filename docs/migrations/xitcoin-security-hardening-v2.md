# Xitcoin security hardening v2

Upgrade name: `xitcoin-security-hardening-v2`

This coordinated binary upgrade changes which `x/bridge` transactions are
valid and what they write, how much gas some EVM transactions use and which
accounts they create, which Cosmos transaction signatures are valid (see
[Transaction signature encoding](#transaction-signature-encoding)) and the
result codes of failed bridge transactions (see
[Bridge error codes](#bridge-error-codes)) and makes the result of a
transaction independent of the node's mempool (see
[Mempool removal during block execution](#mempool-removal-during-block-execution)),
so every validator must switch
binaries at the same height. Its handler also raises the `min_self_delegation`
of existing validators to the `x/validatoradmission` minimum, removes
validator approvals stored under a non-canonical operator spelling and stores
the bridge signer set version. It adds three keys to the existing bridge store
(see [Bridge processing records](#bridge-processing-records)), adds or removes
no store, and the bridge consensus version is unchanged.

## Run this binary only from the upgrade height

None of these rules is gated by height: the binary applies them to every
block it executes. Run it only from the `xitcoin-security-hardening-v2`
upgrade height, never for earlier blocks:

- Do not install it on a validator or full node before the upgrade halt, and
  do not use it to synchronize from genesis. It rejects the 65-byte
  signatures of the `xitcoin-testnet-v2-1` gentxs at `InitChain`, and every
  earlier transaction signed by `xitcoind` (65 bytes, `V` 0 or 1) or
  executed under the earlier bridge, gas and admission rules, so replaying
  history with it fails or diverges.
- A node that synchronizes from genesis runs each release for its own height
  range: the earlier binaries up to the upgrade height (see
  [testnet-status.md](../testnet-status.md)), then this one. With cosmovisor,
  install this binary as the `xitcoin-security-hardening-v2` upgrade, not as
  genesis.
- The `xitcoind` client of this release may be used before the upgrade to
  sign transactions (its 64-byte signatures are valid on both sides of the
  upgrade), but not to run the node.

## Bridge validity changes

Before this release `x/bridge` parsed amounts two ways.
`Attestation.Validate`, `MsgInitiateOutboundTransfer.ValidateBasic`,
route-configuration validation and the limit checks used
`big.Int.SetString(s, 10)`, which reads `"010"` and `"+10"` as 10. Minting,
burning, the outstanding cap and genesis import used
`sdkmath.NewIntFromString`, which is `SetString(s, 0)` and reads `"010"` as
octal 8 (and rejects `"08"`). An outbound transfer of `"010"` therefore
counted 10 against the daily limit, burned 8, and emitted
`bridge_outbound_burned` with `amount="010"`. Since `bridge-relayer` commit
`5c47605` the relayer skips such an event with an
`xitcoin_outbound_event_skipped` alert instead of stopping on the block, so
the loss was silent: the holder's 8 XTC were burned and never released. (A
raw destination that ethers cannot parse, such as a bad-checksum mixed-case
address, a leading space or a `0X` prefix, was skipped the same way.) The
route limits were parsed with their errors ignored, so a limit that only one
parser accepted could leave a nil integer behind.

From this upgrade:

- One parser (`types.ParseAmount`) reads every amount and route limit. It
  accepts only the canonical decimal form of an integer in `[1, 2^256-1]`:
  digits only, no sign, no leading zero, no whitespace, no prefix or separator.
  A genesis `outstanding_amount` may also be `0`.
- `bridge_outbound_burned` carries the burned amount (`amount.String()`) and
  the destination in its EIP-55 form, never the raw request strings.
- Route IDs must be 1 to 96 ASCII bytes from `[a-z0-9_-]` (non-ASCII letters
  and digits were accepted before).
- Attestation destinations must be printable ASCII without spaces. Source
  references must be exactly 32 hexadecimal bytes with an optional `0x` or
  `0X` prefix and any letter case, without whitespace. Before, both were
  trimmed, so whitespace variants of one attestation shared a signed digest.
- Route-configuration signer and guardian addresses must be spelled exactly.
  Before, `" 0x…"` passed validation and then resolved to the zero address (or
  a nibble-shifted one), silently disabling that signer or the guardian.
- `update_route_config` cannot set `max_outstanding_amount` below the current
  `outstanding_amount` (it would break `outstanding <= cap` and make the
  exported genesis invalid). A cap equal to the outstanding amount already
  stops every new mint.
- Mint arithmetic cannot overflow: a sum beyond 256 bits is a limit breach.

The relayer already produces exactly these forms, so no relayer or signer
change is required.

## Bridge processing records

The typed bridge queries (`/xitcoin/bridge/v1/...`, see
[bridge-architecture.md](../bridge-architecture.md#queries)) need state that
earlier binaries did not keep. From the upgrade height:

| Store key | Value | Written by |
| --- | --- | --- |
| `0x0a` followed by the attestation ID | protobuf `AttestationRecord`: every approved field, destination chain ID, payload hash, signing digest, recovered approvers, signer set version, block height, transaction hash | the transaction that processes the attestation (`MsgSubmitAttestation`), with the replay key |
| `0x0b` followed by the request ID | protobuf `OutboundTransferRecord`: route, sender, EIP-55 destination, amount, nonce, block height, transaction hash | the transaction that burns (`MsgInitiateOutboundTransfer`) |
| `0x0c` | signer set version, 8 bytes big-endian | the upgrade handler, `MsgInitializeRouteConfig`, genesis import, and every `update_route_config` that replaces the set of bridge signers (+1) |

Every value is deterministic: the height is the block height, the
transaction hash is SHA-256 of the transaction bytes that every validator
executes, and the approvers are recovered from the submitted signatures. The
writes belong to the transaction and roll back with it.

- The handler stores signer set version `1` if a route is configured and no
  version is stored (`MigrateBridgeSignerSetVersion`); version 1 identifies
  the signer set in force at the upgrade. Changing only the order or the
  spelling of the signer addresses keeps the version. A route with no stored
  version reads as version 1.
- Nothing is backfilled. A source deposit processed before the upgrade (or
  imported from `processed_source_deposits` without a record) is reported as
  `ATTESTATION_STATE_PROCESSED_WITHOUT_RECORD`, never as absent. An outbound
  burn made before the upgrade has no record and its query returns 404, which
  does not mean that it was not burned: verify such a burn from its
  `bridge_outbound_burned` event.
- Genesis gains `signer_set_version`, `daily_usage` (the most recent
  daily-limit bucket, `{"utc_day", "amount"}`), `attestation_records` and
  `outbound_transfers`; all are optional on import. An export no longer
  drops the daily usage: imported on the same UTC day, the bucket keeps
  counting against `daily_limit` (before, an export and import mid-day reset
  it). Validation requires every attestation record to match its replay key
  and digests and to be listed in `processed_source_deposits`, and every
  outbound record to match its request ID and not exceed `outbound_nonce`.
  It also requires `signer_set_version` to be at most 2^64-2 (a rotation
  from that version is rejected, so the version never wraps), every record
  to come from the route's source chain with a signer set version no later
  than the genesis one, and the approvers of a record of the current signer
  set version to be configured bridge signers (a record of an earlier version
  was verified against signers that a rotation may have removed). At
  `InitGenesis` every record must have been processed on the importing chain
  (`destination_chain_id`), so records cannot be carried to a chain with
  another chain ID, and `daily_usage.utc_day` must not be later than the UTC
  day of the genesis time. The daily usage may exceed `daily_limit`: a signed
  update can lower the limit below the usage of the day, and the export keeps
  the exact usage.
- The records cost gas. Measured on the bridge store with the default KV gas
  costs, `MsgSubmitAttestation` uses about 22,000 more gas (a 568-byte
  record: 22,033 gas) and `MsgInitiateOutboundTransfer` about 11,000 more
  (10,970 gas). Set relayer and wallet gas limits with headroom above these,
  for example by simulating each transaction and applying the usual
  adjustment factor rather than reusing a limit measured before the upgrade.
- The existing `AttestationStatus` query keeps its path and two-field
  response, so clients pinned to it are unaffected.

## Precompile execution changes

The release also changes how some EVM calls to the precompiles execute, so
these too take effect for every validator at the upgrade height. They apply
only where the precompile is active: on xitcoin-testnet-v2-1 only the native
WERC20 precompile (`0xEeee...EEeE`) is; `evmd`'s default genesis activates
every static precompile. Details: `docs/precompile-attack-simulations.md`.

- The query (view) methods of every stateful precompile run on a context
  whose writes are reverted. Before, gov `getTallyResult` on a proposal in
  its voting period deleted the votes it counted, and distribution
  `delegationRewards` and `delegationTotalRewards` incremented validator
  periods, even from a STATICCALL. No migration: the extra validator periods
  are valid accounting; deleted votes cannot be restored.
- ICS-02 `updateClient` with an empty client message reverts instead of
  panicking (the panic aborted the transaction).
- The WERC20 precompile rejects value sent with a method that is not payable
  (only `deposit`, receive and the fallback are). Value sent that way before
  the upgrade stays at the WERC20 address.
- A DELEGATECALL to a stateful precompile no longer panics on its missing
  call value: with empty calldata it reverts, and ERC-20 precompile methods
  run read-only.
- A precompile call that fails keeps the gas that its Cosmos work consumed,
  like any EVM call that reverts; only the remaining gas goes back to the
  caller. Before, a failed call was charged its base cost (`RequiredGas`)
  only, so a contract could make the Cosmos work of a failing call for free
  up to 20 times per transaction (the precompile call limit). Measured on
  the attack-simulation chain: a staking `delegate` above the balance on
  top of an existing delegation costs 67,695 gas instead of 7,880 (59,815 of
  native work), and a transaction that repeats it 19 times in a loop
  1,417,285 gas instead of 193,875. Successful calls cost the same as
  before. The bank and ERC-20 precompiles, WERC20 included, price their
  calls with flat costs and meter no store gas: their calls cost the same,
  failed or not, so on xitcoin-testnet-v2-1 (only WERC20 active) no call
  changes cost.
- The query (view) methods also discard the events emitted on their
  reverted context. No query emits balance events today; a future one would
  otherwise have its `coin_spent` and `coin_received` events turned into EVM
  balance changes for coins that the bank never moved.

## EVM account changes (EIP-161)

Every EVM call touches its target: a STATICCALL adds a zero balance to it,
and a call to a precompile creates its state object. Before this release
the StateDB wrote such an object as a new, empty auth account (with an
account number) even when it held nothing. A contract could create one
account per touched address for the gas of a cold account access (2,600 gas,
about 3,100 with the call), state growth about ten times cheaper than an
account creation on Ethereum, which deletes touched empty accounts at the
end of each transaction (EIP-161). Measured: a transaction that STATICCALLs
53 fresh addresses created 53 accounts.

From this upgrade an account is not written if it did not exist before the
transaction, is still empty when the transaction commits (nonce 0, zero
balance, no code) and has no storage. Gas is unchanged: the touch costs what
it did, it only no longer creates an account.

- An account that existed before the transaction is never deleted, even if
  it is empty in the EVM sense (it may hold other denominations or a public
  key), and neither is an account that something else created during the
  transaction (a precompile sending coins to it, for example).
- Receiving funds, contract creation (CREATE and CREATE2, which set the
  nonce to 1), an EIP-7702 authorization (which raises the nonce) and a
  storage write still create the account. An address that was touched while
  empty and later receives funds gets its account then; a CREATE2 deployment
  to such an address keeps its account and funds.
- Account numbers are derived from the block height, the app hash, the
  transaction index and the address (`authtypes.GenerateID`), not from a
  counter, so an account that is not written takes no number and changes no
  other account's number.
- Accounts that touches created before the upgrade stay; nothing is deleted.

### Notes for wallets and dapps

- Gas estimates of transactions that make failing precompile calls (a
  contract that catches a failed delegation and carries on, for example)
  rise by the Cosmos work of each failed call: estimate the gas again with
  `eth_estimateGas` rather than reusing a limit measured before the upgrade.
  A transaction whose gas limit was tuned to the old cost can now run out of
  gas inside the precompile call. Transactions that only make successful
  precompile calls are not affected.
- A precompile call that fails returns the remaining gas, not all of it: a
  caller that passes a fixed gas stipend to a precompile and retries on
  failure spends that stipend's consumed part on every attempt. This holds
  when an EVM call that the precompile makes itself fails, such as the token
  `balanceOf` query or `transfer` of an ICS-20 transfer of a native ERC-20
  token: the failed internal call is charged the gas it used, before
  refunds. Measured with a 2,000,000 gas limit: a failed ICS-20 transfer
  uses 175,741 gas when the token's `transfer` reverts and 114,226 when a
  non-standard token's `balanceOf` reverts; before, both used all
  2,000,000. As in the EVM, a call that runs out of gas or halts on an
  invalid instruction consumes all the gas it was given.
- A successful EVM call that a precompile makes itself (the token
  `balanceOf` queries and `transfer` of an ICS-20 transfer of a native
  ERC-20 token) is charged the gas it used before refunds; the refunds it
  earns are refunded with the transaction's, once, within the EIP-3529 cap
  of a fifth of the gas used. Before, it was charged its gas after refunds,
  computed from the transaction's refund counter with the full refund of
  internal calls: refunds that the transaction earned before the precompile
  call paid for the internal call and were then refunded again at the end
  of the transaction. Measured: an ICS-20 transfer of a native ERC-20 token
  costs 306,636 gas per conversion whether or not the transaction earned
  refunds before; before, 39,800 gas of earlier refunds took 25,023 gas off
  each conversion. Without earlier refunds the cost is unchanged; an
  internal call that earns refunds itself (a token transfer that empties a
  balance, for example) costs up to those refunds more within the
  precompile call, refunded at the end of the transaction within the cap.
- An address that a transaction only touches (a STATICCALL, a zero-value
  call to a precompile, a zero-balance SELFDESTRUCT beneficiary) no longer
  gets a Cosmos account: `x/auth` queries for it return "not found", as
  they do for any unused address. Fund an address to create its account.
  EVM queries (`eth_getBalance`, `eth_getTransactionCount`, `eth_getCode`)
  answer as before: zero, zero and empty.

## Transaction signature encoding

Before this release the `eth_secp256k1` key accepted a Cosmos transaction
signature both as 64 bytes `R || S` and as 65 bytes with any 65th byte (`V`),
which it dropped unchecked. The ante handler had no length check. Anyone who
saw a broadcast transaction could re-wrap the same signed content with a `V`
added, changed or removed (257 encodings per signature) and broadcast it: a
different `TxRaw` and transaction hash, valid at the same sequence, paid by
the signer. On a local chain every such copy passed `CheckTx` on a node that
had not seen the original, and the copy a proposer included first executed
while the original failed with code 32 (account sequence mismatch). A client
that tracks its transactions by hash (the faucet, the bridge relayer,
exchanges, explorers) saw a transaction fail whose transfer had in fact
happened. The same held for each member signature of a multisig and for
EIP-712 signatures.

From this upgrade an `eth_secp256k1` signature, alone or as a multisig member,
has exactly one accepted encoding, with `S` in the lower half of the curve
order:

| Signing path | Signed message | Accepted encoding | Produced by |
| --- | --- | --- | --- |
| `SIGN_MODE_DIRECT`, `SIGN_MODE_LEGACY_AMINO_JSON` | Keccak-256 of the sign bytes | 64 bytes `R \|\| S`, no `V` | Keplr, Leap, Cosmostation, CosmJS signers, Hermes; `xitcoind` from this release |
| EIP-712 (current or legacy typed data) | the EIP-712 representation of the sign bytes | 65 bytes `R \|\| S \|\| V`, `V` 27 or 28 and matching the key | `eth_signTypedData_v4` (MetaMask), the Ledger Ethereum app (`xitcoind --ledger`) |

The 64-byte form is the one that the Cosmos wallets and Hermes send and that
the Cosmos SDK uses for `secp256k1` keys. A copy with a `V` appended to a
sign-bytes signature, an EIP-712 signature without its `V` or with the other
one, and a high `S` are rejected. A wrong length or a 65-byte signature whose
`V` is not 27 or 28 is rejected by the ante handler with code 4
(`ErrUnauthorized`) and a log naming the problem (`signature 0: a 65-byte
eth_secp256k1 signature must be an EIP-712 signature with V 27 or 28, got V 1:
a signature over the sign bytes is 64 bytes (R || S), without V`); any other
mismatch fails signature verification, also code 4. Ethereum transactions
(`MsgEthereumTx`) and precompile calls do not use this verification.

A multisig must also carry exactly one signature per member marked in its
bit array, in a canonically encoded bit array (no bit set past the last
member) and a canonically encoded `MultiSignature`: the SDK ignores
signatures past the marked members, padding bits and non-minimal length
prefixes, so a third party could otherwise append a signature or flip a
padding bit in a signed multisig transaction. These are rejected with code 4
(`multisig carries 3 signatures for 2 members marked in its bit array`,
`multisig bit array has a bit set past its last member`,
`multisig signature is not canonically encoded`).

The `xitcoind` keyring signed Cosmos transactions with 65 bytes (`V` 0 or 1)
until this release. Its signer (`ethsecp256k1.PrivKey.Sign`) now returns the
64-byte form, so every `tx` command, `tx sign`, `tx multisign` and
`genesis gentx` of the new binary produces it; the JSON-RPC signing methods
(`eth_sign`, `eth_signTypedData`, `eth_sendTransaction`) add the recovery ID
themselves and are unchanged. A signature of the new binary is valid on the
current network too, which accepts both lengths.

Wallet and client impact:

- Keplr, Leap, Cosmostation, CosmJS-based signers, Hermes, MetaMask EIP-712
  and Ledger (`xitcoind --ledger`) need no change.
- Operators, the faucet and the administrative multisig members must sign
  with the new `xitcoind` binary. Transactions signed with an older binary,
  including offline or partially signed multisig transactions, must be signed
  again if they are broadcast after the upgrade height.
- The bridge relayer's Xitcoin submitter signs with `V` 0 or 1 and requires
  65 bytes: it must switch to the 64-byte form before the upgrade height (see
  the operator checklist).
- What remains: a `SIGN_MODE_LEGACY_AMINO_JSON` transaction, which Ledger
  and `tx multisign` produce, signs a JSON rendering of its content, not its
  `body_bytes` and `auth_info_bytes` (SDK ADR-076). A third party can still
  re-encode those bytes without invalidating the signatures: the protobuf
  encoding of the body and auth info (field order, non-minimal varints), the
  presence of a signer's public key that the account already stores, and,
  when more multisig members signed than the threshold requires, the removal
  of the surplus signatures. Track amino-JSON transactions, including every
  administrative multisig transaction, by signer and sequence, not by hash
  alone. `SIGN_MODE_DIRECT` transactions of eth_secp256k1 keys (single or
  multisig) have a single encoding.

[transaction-signatures.md](../transaction-signatures.md) is the client
reference. The rule needs no state migration, but it is not height-gated:
see [Run this binary only from the upgrade height](#run-this-binary-only-from-the-upgrade-height).

## Mempool removal during block execution

The SDK lets a Cosmos transaction omit the public key from its signer info
once the account stores it. When such a transaction is executed in a block,
BaseApp removes it from the node's application mempool after the ante
handler and before the messages, and turns an error or a panic of that
removal into the transaction's result. The EVM mempool read each signer's
address from the public key of its signer info (the SDK's
`DefaultSignerExtractionAdapter`) and panicked on the missing key: on a node
running the EVM mempool the transaction failed with code 111222 (fee and
sequence consumed, messages not run), while a node whose mempool is disabled
by its configuration (`mempool.max-txs` below zero, the SDK no-op mempool)
executed it. Anyone could send such a transaction and any proposer could
include it, which would split the validators between two application
hashes. The same lookup also made the EVM mempool refuse the transaction at
`CheckTx` and the proposal handler leave it out of its blocks.

From this release:

- the EVM mempool, its Cosmos pool and the proposal handler read signer
  addresses from the transaction's signers (`GetSigners`), which do not
  depend on the signer info, and otherwise return the same signer data;
- removing a transaction from the mempool during block execution can no
  longer change its result: an error or a panic of that removal is logged
  and ignored, so a node with and a node without the EVM mempool produce the
  same results and application hash.

Such a transaction executes normally on every node. No state migration is
needed. The SDK fork has the same pattern (`DefaultSignerExtractionAdapter`
and BaseApp's finalize-time removal), as do upstream Cosmos SDK and Cosmos
EVM; the fix is applied on the Xitcoin side.

## Bridge error codes

Before this release every failed bridge transaction reported code `1`,
codespace `undefined`, so a client could only parse the log. From this
upgrade the errors are registered in codespace `bridge` with the stable codes
below. Result codes are part of the consensus results of a block, which is why
this change rides this upgrade. The logs keep the error text (a wrapped error
reads `<detail>: <description>`, for example `duplicate signer approval:
invalid bridge approvals`). An invalid account address reports `sdk`/`7` and a
wrong authority `sdk`/`4`. Code `1` now only means an internal error. Queries
keep their gRPC status codes. [bridge-architecture.md](../bridge-architecture.md#error-codes)
lists the client action for each code.

| Code | Error | Code | Error |
| --- | --- | --- | --- |
| 2 | `ErrEmptyRequest` | 21 | `ErrAttestationSourceChainMismatch` |
| 3 | `ErrInvalidRouteID` | 22 | `ErrAttestationAlreadyProcessed` |
| 4 | `ErrNonCanonicalAmount` | 23 | `ErrAttestationExpired` |
| 5 | `ErrAmountOutOfRange` | 24 | `ErrSettlementUnavailable` |
| 6 | `ErrInvalidAttestation` | 25 | `ErrSettlementDirection` |
| 7 | `ErrInvalidCronosDestination` | 26 | `ErrBlockedDestination` |
| 8 | `ErrInvalidXitcoinDestination` | 27 | `ErrTransferLimitExceeded` |
| 9 | `ErrInvalidChainID` | 28 | `ErrDailyLimitExceeded` |
| 10 | `ErrInvalidRouteConfig` | 29 | `ErrOutstandingLimitExceeded` |
| 11 | `ErrInvalidControlAction` | 30 | `ErrInsufficientOutstanding` |
| 12 | `ErrInvalidGuardianPause` | 31 | `ErrMaximumSupplyExceeded` |
| 13 | `ErrInvalidSignature` | 32 | `ErrCapBelowOutstanding` |
| 14 | `ErrInvalidApprovals` | 33 | `ErrControlActionNotActive` |
| 15 | `ErrRouteDisabled` | 34 | `ErrControlActionProcessed` |
| 16 | `ErrRoutePaused` | 35 | `ErrControlPayloadMismatch` |
| 17 | `ErrRouteAlreadyPaused` | 36 | `ErrControlNonceGap` |
| 18 | `ErrRouteNotPaused` | 37 | `ErrGuardianPauseRouteMismatch` |
| 19 | `ErrRouteAlreadyInitialized` | 38 | `ErrGuardianPauseExpired` |
| 20 | `ErrAttestationRouteMismatch` | 39 | `ErrSignerSetVersionExhausted` |

The bridge relayer treats every non-zero code as a failure and does not parse
logs, so it needs no change; it can now classify failures by code.

## Validator `min_self_delegation` migration

Genesis transactions are exempt from the admission minimum, so the four
`xitcoin-testnet-v2-1` validators kept `min_self_delegation = 1` while
self-bonding 5,000,000 XTC. For every validator whose `min_self_delegation` is
below the on-chain minimum, the handler compares the operator's own delegation,
valued as the staking module values it before jailing an operator, with the
minimum:

- self-delegation at least the minimum: `min_self_delegation` is raised to the
  minimum, with an info log and a `xitcoin_min_self_delegation_raised` event;
- self-delegation below the minimum (for example after a downtime slash): the
  validator is left unchanged, with an error log and a
  `xitcoin_min_self_delegation_below_minimum` event giving its self-delegation.

The second case does not fail the upgrade. Raising the value would put the
validator in breach at once (any self-undelegation jails it, and a jailed
validator below its minimum cannot unjail), and failing the upgrade would halt
the network for one validator. Its operator should self-delegate up to the
minimum and then raise `min_self_delegation` with `MsgEditValidator`, or the
admission authority can revoke it. If the on-chain minimum cannot be used
(unparsable, not positive or not in the bond denomination) no validator is
changed and a `xitcoin_min_self_delegation_migration_skipped` event is
emitted. Running the migration again changes nothing.

After the upgrade the staking module enforces the minimum for these
validators. The four `xitcoin-testnet-v2-1` validators self-delegate exactly
5,000,000 XTC, so without a top-up the handler sets `min_self_delegation`
exactly equal to their self-delegation: any downtime slash (1% of the
validator's stake on the testnet, 50,000 XTC of a 5,000,000 XTC
self-delegation) would jail the validator and leave it unable to unjail until
it self-delegates the slashed amount again. Checklist step 3 is therefore
required. (A double-sign slash tombstones the validator, which no margin
changes.)

## Validator admission changes

Found by the validator admission attack simulations
([validator-admission-attack-simulations.md](../validator-admission-attack-simulations.md)).

- Approvals are stored and looked up under the canonical (lower-case bech32)
  operator address. The bech32 decoder also accepts the upper-case spelling of
  an address, and approvals used to be stored under the spelling given: a
  `MsgRevokeValidator` spelling the operator in upper case jailed its
  validator but deleted nothing, so the lower-case approval stayed and the
  validator could unjail at once, while an approval spelled in upper case
  approved nobody (the staking hook checks the canonical address). From the
  upgrade, an approval or revocation acts on the operator it names, whatever
  the spelling, and `MsgUnjail` or `MsgCreateValidator` spelled in upper case
  is judged as the operator it names. The handler removes every approval
  stored under another spelling (an upper-case or malformed address) with an
  error log and a `xitcoin_validator_approval_removed` event giving the stored
  spelling and its canonical form. Such an entry never matches again from this
  release, so its removal changes no admission decision; the authority
  approves the operator again (any spelling) if it meant to.
- A revocation made before the upgrade with a non-canonical spelling deleted
  nothing, and the handler cannot detect it: the canonical approval it was
  meant to remove is stored like any other approval. Checklist step 2 finds
  and repeats such revocations before the upgrade.
- A genesis must spell every approved operator canonically (lower-case
  bech32), in `approved_validators` and in the gentxs. Before, the
  duplicate check compared spellings, so a genesis could list one operator
  twice under two spellings (counting twice against
  `max_approved_validators`, storing one approval), and a gentx's operator
  was matched by its exact spelling. A non-canonical spelling is now
  rejected with the canonical form in the error. Genesis files exported
  after the upgrade are canonical (the handler removed the other entries).
- A `MsgCreateValidator` whose `value` has no amount is rejected by the
  admission ante handler. Before, the comparison with the minimum panicked
  for an approved operator: the transaction failed either way, but a block
  proposer could include it and get a panic result code instead of an
  admission error.
- A governance proposal cannot carry a restricted message (validator creation
  or unjail, mint parameters, a grant for them, at any depth of `MsgExec` or
  nested proposals): the ante handler checks the messages of a proposal, and
  an `x/gov` hook checks every new proposal, whatever the path (transaction,
  `MsgExec`, governance precompile). Release binaries keep executable proposals
  disabled, so this changes nothing on the testnet or mainnet today; the hook
  also rejects every proposal while they are disabled.

## Operator checklist

1. Before proposing the upgrade height, run `xitcoind query bridge route` and
   confirm that `max_transfer_amount`, `daily_limit` and
   `max_outstanding_amount` are canonical decimals, that the route ID is ASCII
   and that no signer or guardian address has surrounding whitespace. The
   handler never rewrites a stored route: if it fails the new validation it
   emits `xitcoin_bridge_route_config_invalid` and the route stays unusable
   (no mint, burn or update) until a later upgrade repairs it.
2. Required, before scheduling the upgrade: the admission authority
   compares the on-chain approvals with the set of operators it intends to
   have approved. For every operator it ever approved or revoked, query
   `xitcoind query validator-admission validator <xtcvaloper…>` with the
   lower-case spelling (the pre-upgrade binary looks up the exact spelling
   given) and confirm the answer matches the intended set; also list the
   authority's revocations
   (`xitcoind query txs --query "message.action='/cosmos.evm.validatoradmission.v1.MsgRevokeValidator'"`)
   and look for a `validator_address` spelled in upper case. A revocation
   spelled that way jailed the validator but deleted nothing before this
   upgrade, so the operator is still approved (and may already have
   unjailed). The upgrade handler cannot detect it: re-issue the revocation
   with the lower-case spelling (the pre-upgrade binary then deletes the
   stored approval, and jails the validator again if it has unjailed since),
   and query again until no operator outside the intended set is approved.
3. Required, before the upgrade height: each validator operator tops up its
   self-delegation with a margin above the 5,000,000 XTC minimum, by
   delegating from the operator account to its own validator, for example
   `xitcoind tx staking delegate <xtcvaloper…> 110000000000000000000000axtc --from <operator key>`.
   The suggested margin is 110,000 XTC: it keeps the self-delegation above
   the minimum after two consecutive 1% downtime slashes
   (5,110,000 × 0.99² ≈ 5,008,000 XTC), and each validator account held
   250,000 liquid XTC after genesis, which leaves about 140,000 XTC for fees
   and a later top-up. Check the current liquid balance with
   `xitcoind query bank balances <operator address>` first; the margin must be
   more than 50,505 XTC to survive even one slash. Then query each validator
   (`xitcoind query staking validator`) and its operator self-delegation and
   confirm that it is above 5,000,000 XTC. A validator whose self-delegation
   is below the minimum at the upgrade height is not migrated.
4. Before the upgrade height: deploy the bridge relayer release that signs
   Xitcoin transactions with 64-byte signatures, and have operators, the
   faucet and the administrative multisig members sign with the new
   `xitcoind` binary (its signatures are valid before and after the upgrade).
   Discard any transaction signed with an older binary and not yet broadcast
   (see [Transaction signature encoding](#transaction-signature-encoding)).
5. Upgrade every validator binary at the agreed height, not before: the new
   binary must not execute any block below the upgrade height (see
   [Run this binary only from the upgrade height](#run-this-binary-only-from-the-upgrade-height)).
6. After the upgrade, check the upgrade block events and confirm that every
   validator reports `min_self_delegation = 5000000000000000000000000` and a
   self-delegation above it.
7. After the upgrade, confirm that the bridge queries answer, for example
   `curl <api>/xitcoin/bridge/v1/routes/0x21121c16b53a726056a6683f00c7eb4da5501ce8a2abc8a4677e06f1e94b5cd9`
   or `xitcoind query bridge route-config 0x21121c16b53a726056a6683f00c7eb4da5501ce8a2abc8a4677e06f1e94b5cd9`,
   and report `signer_set_version` `1`.
8. After the upgrade, look for `xitcoin_validator_approval_removed` events in
   the upgrade block. The admission authority approves again any operator it
   meant to approve (the testnet approvals are expected to be canonical, in
   which case there is none).

## Known issue outside this upgrade: relayer route ID

The live route was initialized with `route_id` set to the Cronos `bytes32`
route identifier `0x21121c16…5cd9` (it satisfies the new route-ID rule). The
`bridge-relayer` Xitcoin destination still hard-codes the label
`cronos-testnet-xitcoin-testnet` as the `route_id` it signs and submits
(`src/xitcoin-destination.js`, `docs/PROTOCOL.md`). Until the relayer uses the
`bytes32` route ID, every inbound `MsgSubmitAttestation` is rejected with
`ErrAttestationRouteMismatch`. This needs a relayer change and is not part of
this upgrade.
