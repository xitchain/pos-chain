# CHANGELOG

## UNRELEASED

### DEPENDENCIES

- Bump Cosmos SDK to `v0.55.2` (Xitcoin fork, armor patch re-applied), CometBFT to `v0.40.1` and IBC-Go to `v11.2.1-rc.2`, whose module path is now `github.com/lfdt-ibc/ibc-go/v11`. Port of [cosmos/evm\#1362](https://github.com/cosmos/evm/pull/1362): legacy-subspace arguments and `SIGN_MODE_TEXTUAL` removed, mempool `InsertOption`/`PooledTx`, staking `key_rotation_fee_pool` module account, `AfterValidatorConsKeyUpdated` hook. New upgrade handler `xitcoin-sdk-v0.55` (module migrations, `key_rotation_fee` = 100 XTC).

- [\#1232](https://github.com/cosmos/evm/pull/1232) Bump `ibc-go` to `v11.1.0`.

### API-BREAKING

- [\#1146](https://github.com/cosmos/evm/pull/1146) Remove `EndBlocker` based mempool updates, use `PrepareCheckStater` instead.

### IMPROVEMENTS

- Community votes: proposals without message are accepted, proposals that carry a message stay refused, and forfeited deposits go to the validator incentive treasury (upgrade `xitcoin-community-votes-v1`, see `docs/community-votes.md`).
- Slashed stake and consensus key rotation fees are paid to the validator incentive treasury instead of being burned. State-machine change: every validator of a network must switch to it together.
- [\#758](https://github.com/cosmos/evm/pull/758) Cleanup precompiles abi.json.
- [\#810](https://github.com/cosmos/evm/pull/810) Fix integration test suite to resolve lock contention problem from external app injection
- [\#811](https://github.com/cosmos/evm/pull/811) Use sdk's DefaultBondDenom for default evm denom in genesis.
- [\#823](https://github.com/cosmos/evm/pull/823) Remove authz dependency from test suite and EvmApp interface
- [\#829](https://github.com/cosmos/evm/pull/829) Seperate test app interface
- [\#968](https://github.com/cosmos/evm/pull/968) Use normal gas config in ibc transfer to prevent potential DoS attack
- [\#1029](https://github.com/cosmos/evm/pull/1029) Mark EvmCoinInfo.Decimals field as deprecated
- [\#1079](https://github.com/cosmos/evm/pull/1079) Access Control List is now case-insensitive
- [\#1103](https://github.com/cosmos/evm/pull/1103) Align normal gas metering in ibc erc20 callback.
- [\#1108](https://github.com/cosmos/evm/pull/1108) Add json-rpc http server request body limit.
- [\#1118](https://github.com/cosmos/evm/pull/1118) Cache chain denom for evm mempool
- [\#1008](https://github.com/cosmos/evm/pull/1008) Stop enforcing JSON-RPC global filter cap and allow reclaim filters via configurable idle timeout.
- [\#1130](https://github.com/cosmos/evm/pull/1130) Use `sdk.ValidateAuthority` in `x/vm`, `x/erc20`, and `x/feemarket` `MsgServer` handlers so authority can optionally be centralized via the consensus `AuthorityParams` introduced in cosmos-sdk v0.54.
- [\#1164](https://github.com/cosmos/evm/pull/1164) Remove zero gas config from `ics20.transferWithStateDB` so inner KV ops in ICS20 transfer execution are metered, mirroring [\#1103](https://github.com/cosmos/evm/pull/1103).
- [\#1220](https://github.com/cosmos/evm/pull/1220) Use latest block for setting txn defaults in rpc call.
- [\#1232](https://github.com/cosmos/evm/pull/1232) Validate ICS-20 acknowledgement encoding in the erc20 IBC v2 middleware.
- [\#1243](https://github.com/cosmos/evm/pull/1243) Deploy contracts from an EOA rather than a module account in the test helpers. It is also now required: contract creation bumps the sender's nonce, `SetAccount` persists nonce and balance together, and the EVM commit path may not write a module account's balance.

### FEATURES

- `scripts/verify-xitcoin-mainnet-genesis.py` pins the transaction fees and the block size of the mainnet genesis: floor price and opening base fee of 10,000 gwei, 40,000,000 gas and 4 MiB per block.
- Mainnet identity: the 2-of-3 administrative authority `xtc1gf5cxrt0qf8ct340cmtv7ze7lgyhavwdwkkavq` is compiled into the binary (`evmd/config/network.go`), and `scripts/verify-xitcoin-mainnet-genesis.py` pins the authority, bridge signers, guardian, commission account and validator operators of the mainnet genesis.
- `scripts/verify-xitcoin-mainnet-genesis.py` compares a mainnet candidate with every published testnet by default (`--testnet-genesis` is repeatable), pins the bridge route ID and opening limits, requires distinct bridge roles and refuses the bridge identities of a testnet. Testnet releases ship the `xitcoin-testnet-pq-1` genesis.
- New public test network `xitcoin-testnet-pq-1` (EVM chain ID 101090), with ML-DSA-65 validators from genesis, run alongside `xitcoin-testnet-v2-1` as the rehearsal of the mainnet launch: compiled-in identity and 2-of-3 administrative authority `xtc14eyqufw6lmaz9zc36zmr76srz9j8kram6j8f03` (`evmd/config/network.go`); a node refuses another EVM chain ID and a genesis that keeps the `xitcoin-testnet-v2-1` multisig as an authority. `scripts/verify-xitcoin-mainnet-genesis.py --network testnet-pq` applies the mainnet genesis rules to it. See `docs/testnet-pq.md`.
- Genesis rules (mainnet and `xitcoin-testnet-pq-1`): Cosmos Hub slashing values (`signed_blocks_window` 10000, `min_signed_per_window` 0.05, `slash_fraction_downtime` 0.0001, `downtime_jail_duration` 600s, `slash_fraction_double_sign` 0.05), and genesis validators self-delegate 5,000,000 XTC with `min_self_delegation` 4,900,000 XTC so that a downtime slash never prevents unjailing. See `XITCOIN-VALIDATOR-ADMISSION.md`.

- Bridge commission (`xitcoin-bridge-hardening-v3`): every transfer pays `fee_bps` (default 0.10 %, cap 1 %) of the amount, at least `min_outbound_fee` outbound (default 1 XTC, cap 100 XTC), to `fee_collector`, charged to the client in the same transaction. Outbound burns and releases the net amount (`bridge_outbound_burned.amount`, request ID, record), with `gross_amount` and `fee` alongside; an amount not above the commission is refused (code 40). Outbound commissions are held by the module for 7 days, then paid to the current collector by `MsgCollectOutboundFees` (anyone, CLI `tx bridge collect-outbound-fees`; never by user transfers); inbound commissions are taken only at mint. `Quote` also reports today's room (`max_transfer_amount`, `daily_remaining_amount`, `max_amount_today`). `MsgUpdateFeeParams` (authority only), `FeeParams` and `Quote` queries, genesis `fee_params`. On `xitcoin-testnet-v2-1` the upgrade pays the commissions to the testnet bridge submitter; elsewhere it refuses to run while `evmd.BridgeFeeCollector` is unset. On `xitcoin-testnet-v2-1` it also stores the new Cronos Testnet vault `0x69eAc16c…114F` as endpoint and sets the route limits to 1.5 billion XTC per day and per transfer, outstanding cap 5.25 billion XTC. See `docs/bridge-architecture.md#commission`.
- ML-DSA-65 signature verification precompile at `0x0000000000000000000000000000000000000900` (FIPS 204, empty context; 13 500 gas + 8 gas per 32-byte word of message; EIP-8051 style), Solidity library `MLDSA65.sol` and example wallet `MLDSA65Wallet.sol`. Activated in new genesis files and by the `xitcoin-sdk-v0.55` upgrade.

- Accept ML-DSA-65 (`/cosmos.crypto.mldsa65.PubKey`) signatures on Cosmos transactions: ante gas of `max(21000, sig_verify_cost_mldsa65)` per signature, `ml_dsa_65` in the keyring and CLI (`keys add --key-type ml_dsa_65`). See `docs/post-quantum-accounts.md`.

- IBC closed at mainnet launch (ML-DSA-65 consensus keys are not yet supported by IBC light clients): `scripts/verify-xitcoin-mainnet-genesis.py` requires no IBC client, connection or channel, `allowed_clients = []`, ICS-20 disabled and the ICS-20/ICS-02 precompiles inactive. See `docs/ibc-launch-policy.md`.

- Post-quantum validator consensus keys: `evmd testnet init-files` (`--consensus-key-algo`, default `ml_dsa_65`) and `local_node.sh` (`CONSENSUS_KEY_ALGO`, default `ml_dsa_65`) build devnets whose genesis accepts only ML-DSA-65 validator keys; `init-files` approves its genesis validators in x/validatoradmission. The staking precompile accepts ML-DSA-65 consensus keys (1952 bytes) in `createValidator`. `scripts/verify-xitcoin-mainnet-genesis.py` requires `pub_key_types = ["ml_dsa_65"]`, ML-DSA-65 gentx keys and a 100 XTC `key_rotation_fee`. See `docs/validator-consensus-keys.md`.

- [\#589](https://github.com/cosmos/evm/pull/589) Remove parallelization blockers via migration from transient to object store, refactoring of gas, indexing, and bloom utilities.
- [\#768](https://github.com/cosmos/evm/pull/768) Added ICS-02 Client Router precompile
- [\#815](https://github.com/cosmos/evm/pull/815) Support for multi gRPC query clients serve with old binary.
- [\#1082](https://github.com/cosmos/evm/pull/1082) Enable incarnation cache for verify result.
- [\#1096](https://github.com/cosmos/evm/pull/1096) Allow eth_call overrides work with static precompiles.
- [\#1228](https://github.com/cosmos/evm/pull/1228) Respect `ctx.IsSigverifyTx()` in EVM signature verification, mirroring x/auth to allow applications skip redundant ecrecover for txs the node already verified.

### BUG FIXES

- `xitcoind init --chain-id <id>` on a new home wrote the EVM chain ID of `xitcoin-testnet-v2-1` (101089) to `app.toml` for every chain, including mainnet (101088): the default now follows the `--chain-id` flag.
- `scripts/verify-xitcoin-mainnet-genesis.py` failed (`KeyError: 'address'`) on the published `xitcoin-testnet-v2-1` genesis, which holds a module account, and counted module accounts (same address on every network) as reused testnet identities.
- `docs/validator-consensus-keys.md`: disk estimates counted the block only; measured about 50 KB per block with four ML-DSA-65 validators (block store keeps every commit), with pruning guidance.

- [\#1223](https://github.com/cosmos/evm/pull/1223) Reject EVM txs below the base fee at mempool insert instead of silently queuing them.
- [\#1214](https://github.com/cosmos/evm/pull/1214) Emit the canonical CometBFT block hash in the `newHeads` subscription so it matches `eth_getBlockByNumber` (completes [\#725](https://github.com/cosmos/evm/pull/725)).
- [\#1047](https://github.com/cosmos/evm/pull/1047) Resolve EthTxIndex -1 sentinel before uint cast in ReceiptsFromCometBlock, preventing transactionIndex overflow to MaxUint64.
- [\#965](https://github.com/cosmos/evm/pull/965) Fix gas double charging on EVM calls in IBCOnTimeoutPacketCallback.
- [\#869](https://github.com/cosmos/evm/pull/869) Fix erc20 IBC callbacks to check for native token transfer before parsing recipient.
- [\#860](https://github.com/cosmos/evm/pull/860) Fix EIP-712 signature verification to use configured EVM chain ID instead of parsing cosmos chain ID string and replace legacytx.StdSignBytes with the aminojson sign mode handler.
- [\#794](https://github.com/cosmos/evm/pull/794) Fix mempool.max-txs flag not using desired default of 0
- [\#748](https://github.com/cosmos/evm/pull/748) Fix DynamicFeeChecker in Cosmos ante handler to respect NoBaseFee feemarkets' parameter.
- [\#690](https://github.com/cosmos/evm/pull/690) Fix Ledger hardware wallet support for coin type 60.
- [\#769](https://github.com/cosmos/evm/pull/769) Fix erc20 ibc middleware to not to validate sender address format.
- [\#756](https://github.com/cosmos/evm/pull/756) Fix error message typo in NewMsgCancelProposal.
- [\#772](https://github.com/cosmos/evm/pull/772) Avoid panic on close if evm mempool not used.
- [\#774](https://github.com/cosmos/evm/pull/774) Emit proper allowance amount in erc20 event.
- [\#790](https://github.com/cosmos/evm/pull/790) fix panic in historical query due to missing EvmCoinInfo.
- [\#800](https://github.com/cosmos/evm/pull/800) Fix denom exponent validation in virtual fee deduct in vm module.
- [\#1132](https://github.com/cosmos/evm/pull/1132) Patch block-cumulative `log.Index` and eth-only `log.TxIndex` post-execution to fix indexing under BlockSTM.
- [\#817](https://github.com/cosmos/evm/pull/817) Align GetCoinbaseAddress to handle empty proposer address in contexts like CheckTx where proposer doesn't exist.
- [\#814](https://github.com/cosmos/evm/pull/814) Fix duplicated events in post tx processor.
- [\#816](https://github.com/cosmos/evm/pull/816) Avoid nil pointer when RPC requests execute before evmCoinInfo initialization in PreBlock with defaultEvmCoinInfo fallback.
- [\#828](https://github.com/cosmos/evm/pull/828) Validate decimals before conversion to prevent panic when coininfo is missing in historical queries.
- [\#905](https://github.com/cosmos/evm/pull/905) Fix EIP-6780 selfdestruct to properly delete contracts at pre-funded addresses by persisting code and account before DeleteAccount's IsContract check.
- [\#920](https://github.com/cosmos/evm/pull/920) Fix GetCoinbaseAddress to correctly convert validator operator address from Bech32 format to Ethereum address for block.coinbase opcode.
- [\#705](https://github.com/cosmos/evm/pull/705) Fix dynamic precompiles being disabled when EVM state overrides are used in eth_call.
- [\#967](https://github.com/cosmos/evm/pull/967) Fix return value of erc20 ibcv2 middleware to properly reflect application success and middleware failure.
- [\#992](https://github.com/cosmos/evm/pull/992) Respect the provided `gasCap` in `CallEVMWithData` instead of always used the default cap.
- [\#993](https://github.com/cosmos/evm/pull/993) Enforce `src_callback` contract address to match the packet sender for IBC acknowledgement and timeout callbacks to prevent arbitrary contract execution.
- [\#1061](https://github.com/cosmos/evm/pull/1061) Block nested ICS20 forwarding in source callbacks.
- [\#1050](https://github.com/cosmos/evm/pull/1050) Align precompile gas calculation with expected EVM gas semantics.
- [\#1107](https://github.com/cosmos/evm/pull/1107) Skip StateDB commit error transactions during receipt conversion to prevent `invalid message index` errors in block RPCs.
- [\#1216](https://github.com/cosmos/evm/pull/1216) Fix blocking on mempool event bus unsubscribe.

## v0.6.0

Follow the [migration document](docs/migrations/v0.5.x_to_v0.6.0.md) for upgrade instructions.

### BREAKING CHANGES

- Removed IBC Transfer wrapper. Users are now required to use the precompile to transfer ERC20 tokens.
- Added StateDB as a parameter to internal EVM calls.

### DEPENDENCIES

### IMPROVEMENTS

### FEATURES

### BUG FIXES

## v0.5.1

## v0.5.0

### DEPENDENCIES

### BUG FIXES

- [\#471](https://github.com/cosmos/evm/pull/471) Notify new block for mempool in time
- [\#492](https://github.com/cosmos/evm/pull/492) Duplicate case switch to avoid empty execution block
- [\#509](https://github.com/cosmos/evm/pull/509) Allow value with slashes when query token_pairs
- [\#495](https://github.com/cosmos/evm/pull/495) Allow immediate SIGINT interrupt when mempool is not empty
- [\#416](https://github.com/cosmos/evm/pull/416) Fix regression in CometBlockResultByNumber when height is 0 to use the latest block. This fixes eth_getFilterLogs RPC.
- [\#545](https://github.com/cosmos/evm/pull/545) Check if mempool is not nil before accepting nonce gap error tx.
- [\#585](https://github.com/cosmos/evm/pull/585) Use zero constructor to avoid nil pointer panic when BaseFee is 0d
- [\#591](https://github.com/cosmos/evm/pull/591) CheckTxHandler should handle "invalid nonce" tx
- [\#642](https://github.com/cosmos/evm/pull/642) "tx not found in mempool" error on chain startup
- [\#643](https://github.com/cosmos/evm/pull/643) Support for mnemonic source (file, stdin,etc) flag in key add command.
- [\#645](https://github.com/cosmos/evm/pull/645) Align precise bank keeper for correct decimal conversion in evmd.
- [\#656](https://github.com/cosmos/evm/pull/656) Fix race condition in concurrent usage of mempool StateAt and NotifyNewBlock methods.
- [\#658](https://github.com/cosmos/evm/pull/658) Fix race condition between legacypool's RemoveTx and runReorg.
- [\#687](https://github.com/cosmos/evm/pull/687) Avoid blocking node shutdown when evm indexer is enabled, log startup failures instead of using errgroup.
- [\#689](https://github.com/cosmos/evm/pull/689) Align debug addr for hex address.
- [\#668](https://github.com/cosmos/evm/pull/668) Fix panic in legacy mempool when Reset() was called with a skipped header between old and new block.
- [\#723](https://github.com/cosmos/evm/pull/723), [\#806](https://github.com/cosmos/evm/pull/806) Fix TransactionIndex in receipt generation to use actual EthTxIndex instead of loop index.
- [\#729](https://github.com/cosmos/evm/pull/729) Remove non-deterministic state mutation from EVM pre-blocker.
- [\#725](https://github.com/cosmos/evm/pull/725) Fix inconsistent block hash in json-rpc.
- [\#727](https://github.com/cosmos/evm/pull/727) Avoid nil pointer for `tx evm raw` due to uninitialized EVM coin info.
- [\#730](https://github.com/cosmos/evm/pull/730) Fix panic if evm mempool not used.
- [\#733](https://github.com/cosmos/evm/pull/733) Avoid rejecting tx with unsupported extension option for ExtensionOptionDynamicFeeTx.
- [\#736](https://github.com/cosmos/evm/pull/736) Add InitEvmCoinInfo upgrade to avoid panic when denom is not registered.
- [\#732](https://github.com/cosmos/evm/pull/732) Fix gas meter race condition in integration tests

### IMPROVEMENTS

- [\#708](https://github.com/cosmos/evm/pull/708) Add configurable testnet validator powers
- [\#698](https://github.com/cosmos/evm/pull/698) Expose mempool configuration flags and move mempool configuration in app.go to helper
- [\#538](https://github.com/cosmos/evm/pull/538) Optimize `eth_estimateGas` gRPC path: short-circuit plain transfers, add optimistic gas bound based on `MaxUsedGas`.
- [\#513](https://github.com/cosmos/evm/pull/513) Replace `TestEncodingConfig` with production `EncodingConfig` in encoding package to remove test dependencies from production code.
- [\#467](https://github.com/cosmos/evm/pull/467) Replace GlobalEVMMempool by passing to JSONRPC on initiate.
- [\#352](https://github.com/cosmos/evm/pull/352) Remove the creation of a Geth EVM instance, stateDB during the AnteHandler balance check.
- [\#496](https://github.com/cosmos/evm/pull/496) Simplify mempool instantiation by using configs instead of objects.
- [\#512](https://github.com/cosmos/evm/pull/512) Add integration test for appside mempool.
- [\#568](https://github.com/cosmos/evm/pull/568) Avoid unnecessary block notifications when the event bus is already set up.
- [\#511](https://github.com/cosmos/evm/pull/511) Minor code cleanup for `AddPrecompileFn`.
- [\#576](https://github.com/cosmos/evm/pull/576) Parse logs from the txResult.Data and avoid emitting EVM events to cosmos-sdk events.
- [\#584](https://github.com/cosmos/evm/pull/584) Fill block hash and timestamp for json rpc.
- [\#582](https://github.com/cosmos/evm/pull/582) Add block max-gas (from genesis.json) and new min-tip (from app.toml/flags) ingestion into mempool config
- [\#580](https://github.com/cosmos/evm/pull/580) add appside mempool e2e test
- [\#598](https://github.com/cosmos/evm/pull/598) Reduce number of times CreateQueryContext in mempool.
- [\#606](https://github.com/cosmos/evm/pull/606) Regenerate mock file for bank keeper related test.
- [\#609](https://github.com/cosmos/evm/pull/609) Make `erc20Keeper` optional in the EVM keeper
- [\#624](https://github.com/cosmos/evm/pull/624) Cleanup unnecessary `fix-revert-gas-refund-height`.
- [\#635](https://github.com/cosmos/evm/pull/635) Move DefaultStaticPrecompiles to /evm and allow projects to set it by default alongside the keeper.
- [\#639](https://github.com/cosmos/evm/pull/639) Remove `/types` and move types into respective folders.
- [\#630](https://github.com/cosmos/evm/pull/630) Reduce feemarket parameter loading to minimize memory allocations.
- [\#577](https://github.com/cosmos/evm/pull/577) Cleanup precompiles boilerplate code.
- [\#648](https://github.com/cosmos/evm/pull/648) Move all `ante` logic such as `NewAnteHandler` from the `evmd` package to `evm/ante` so it can be used as library functions.
- [\#659](https://github.com/cosmos/evm/pull/659) Move configs out of EVMD and deduplicate configs
- [\#664](https://github.com/cosmos/evm/pull/664) Add EIP-7702 integration test
- [\#684](https://github.com/cosmos/evm/pull/684) Add unit test cases for EIP-7702
- [\#685](https://github.com/cosmos/evm/pull/685) Add EIP-7702 e2e test
- [\#680](https://github.com/cosmos/evm/pull/680) Introduce a `StaticPrecompiles` builder
- [\#701](https://github.com/cosmos/evm/pull/701) Add address codec support to ERC20 IBC callbacks to handle hex addresses in addition to bech32 addresses.
- [\#704](https://github.com/cosmos/evm/pull/704) Fix EIP-7702 test cases
- [\#709](https://github.com/cosmos/evm/pull/709) Fix mempool e2e test
- [\#710](https://github.com/cosmos/evm/pull/710) Fix EoA-CA Identification logic
- [\#711](https://github.com/cosmos/evm/pull/711) Add debug_traceCall api
- [\#720](https://github.com/cosmos/evm/pull/720) Refactor systemtests
- [\#734](https://github.com/cosmos/evm/pull/734) Disable evm mempool if max-txs set to -1.
- [\#743](https://github.com/cosmos/evm/pull/743) Apply state overrides to eth_estimateGas api

### FEATURES

- [\#665](https://github.com/cosmos/evm/pull/665) Add EvmCodec address codec implementation
- [\#346](https://github.com/cosmos/evm/pull/346) Add eth_createAccessList method and implementation
- [\#337](https://github.com/cosmos/evm/pull/337) Support state overrides in eth_call.
- [\#502](https://github.com/cosmos/evm/pull/502) Add block time in derived logs.
- [\#633](https://github.com/cosmos/evm/pull/633) go-ethereum metrics are now emitted on a separate server. default address: 127.0.0.1:8100.
- [\#650](https://github.com/cosmos/evm/pull/650) Make staking precompile queries return the full validators' description structure.

### STATE BREAKING

### API-BREAKING

- [\#477](https://github.com/cosmos/evm/pull/477) Refactor precompile constructors to accept keeper interfaces instead of concrete implementations, breaking the existing `NewPrecompile` function signatures.
- [\#594](https://github.com/cosmos/evm/pull/594) Remove all usage of x/params
- [\#577](https://github.com/cosmos/evm/pull/577) Changed the way to create a stateful precompile based on the cmn.Precompile, change `NewPrecompile` to not return error.
- [\#661](https://github.com/cosmos/evm/pull/661) Removes evmAppOptions from the repository and moves initialization to genesis. Chains must now have a display and denom metadata set for the defined EVM denom in the bank module's metadata.

## v0.4.1

### DEPENDENCIES

- [\#459](https://github.com/cosmos/evm/pull/459) Update `cosmossdk.io/log` to `v1.6.1` to support Go `v1.25.0+`.
- [\#435](https://github.com/cosmos/evm/pull/435) Update Cosmos SDK to `v0.53.4` and CometBFT to `v0.38.18`.

### BUG FIXES

- [\#179](https://github.com/cosmos/evm/pull/179) Fix compilation error in server/start.go
- [\#245](https://github.com/cosmos/evm/pull/245) Use PriorityMempool with signer extractor to prevent missing signers error in tx execution
- [\#289](https://github.com/cosmos/evm/pull/289) Align revert reason format with go-ethereum (return hex-encoded result)
- [\#291](https://github.com/cosmos/evm/pull/291) Use proper address codecs in precompiles for bech32/hex conversion
- [\#296](https://github.com/cosmos/evm/pull/296) Add sanity checks to trace_tx RPC endpoint
- [\#316](https://github.com/cosmos/evm/pull/316) Fix estimate gas to handle missing fields for new transaction types
- [\#330](https://github.com/cosmos/evm/pull/330) Fix error propagation in BlockHash RPCs and address test flakiness
- [\#332](https://github.com/cosmos/evm/pull/332) Fix non-determinism in state transitions
- [\#350](https://github.com/cosmos/evm/pull/350) Fix p256 precompile test flakiness
- [\#376](https://github.com/cosmos/evm/pull/376) Fix precompile initialization for local node development script
- [\#384](https://github.com/cosmos/evm/pull/384) Fix debug_traceTransaction RPC failing with block height mismatch errors
- [\#441](https://github.com/cosmos/evm/pull/441) Align precompiles map with available static check to Prague.
- [\#452](https://github.com/cosmos/evm/pull/452) Cleanup unused cancel function in filter.
- [\#454](https://github.com/cosmos/evm/pull/454) Align multi decode functions instead of string contains check in HexAddressFromBech32String.
- [\#468](https://github.com/cosmos/evm/pull/468) Add pagination flags to `token-pairs` to improve query flexibility.

### IMPROVEMENTS

- [\#294](https://github.com/cosmos/evm/pull/294) Enforce single EVM transaction per Cosmos transaction for security
- [\#299](https://github.com/cosmos/evm/pull/299) Update dependencies for security and performance improvements
- [\#307](https://github.com/cosmos/evm/pull/307) Preallocate EVM access_list for better performance
- [\#317](https://github.com/cosmos/evm/pull/317) Fix EmitApprovalEvent to use owner address instead of precompile address
- [\#345](https://github.com/cosmos/evm/pull/345) Fix gas cap calculation and fee rounding errors in ante handler benchmarks
- [\#347](https://github.com/cosmos/evm/pull/347) Add loop break labels for optimization
- [\#370](https://github.com/cosmos/evm/pull/370) Use larger CI runners for resource-intensive tests
- [\#373](https://github.com/cosmos/evm/pull/373) Apply security audit patches
- [\#377](https://github.com/cosmos/evm/pull/377) Apply audit-related commit 388b5c0
- [\#382](https://github.com/cosmos/evm/pull/382) Post-audit security fixes (batch 1)
- [\#388](https://github.com/cosmos/evm/pull/388) Post-audit security fixes (batch 2)
- [\#389](https://github.com/cosmos/evm/pull/389) Post-audit security fixes (batch 3)
- [\#392](https://github.com/cosmos/evm/pull/392) Post-audit security fixes (batch 5)
- [\#398](https://github.com/cosmos/evm/pull/398) Post-audit security fixes (batch 4)
- [\#442](https://github.com/cosmos/evm/pull/442) Prevent nil pointer by checking error in gov precompile FromResponse.
- [\#387](https://github.com/cosmos/evm/pull/387) (Experimental) EVM-compatible appside mempool
- [\#476](https://github.com/cosmos/evm/pull/476) Add revert error e2e tests for contract and precompile calls
- [\#599](https://github.com/cosmos/evm/pull/599) Align jsonrpc apis with geth v1.16.3

### FEATURES

- [\#253](https://github.com/cosmos/evm/pull/253) Add comprehensive Solidity-based end-to-end tests for precompiles
- [\#301](https://github.com/cosmos/evm/pull/301) Add 4-node localnet infrastructure for testing multi-validator setups
- [\#304](https://github.com/cosmos/evm/pull/304) Add system test framework for integration testing
- [\#344](https://github.com/cosmos/evm/pull/344) Add txpool RPC namespace stubs in preparation for app-side mempool implementation
- [\#440](https://github.com/cosmos/evm/pull/440) Enforce app creator returning application implement AppWithPendingTxStream in build time.

### STATE BREAKING

### API-BREAKING

- [\#456](https://github.com/cosmos/evm/pull/456) Remove non–go-ethereum JSON-RPC methods to align with Geth’s surface
- [\#443](https://github.com/cosmos/evm/pull/443) Move `ante` logic from the `evmd` Go package to the `evm` package to
be exported as a library.
- [\#422](https://github.com/cosmos/evm/pull/422) Align function and package names for consistency.
- [\#305](https://github.com/cosmos/evm/pull/305) Remove evidence precompile due to lack of use cases
