# Xitcoin — Validator Admission Policy

## Public identity

- Network name: Xitcoin Testnet
- Cosmos chain ID: `xitcoin-testnet-v2-1`
- EVM chain ID: `101089` (`0x18ae1`)
- Native asset: XTC
- Atomic denomination: `axtc`
- Decimal precision: 18
- Cosmos addresses: `xtc1...`
- Validator addresses: `xtcvaloper1...`
- EVM addresses: `0x...`
- Node program: `xitcoind`

The public name is `Xitcoin Testnet`. `xitcoin-testnet-v2-1` is its active technical Cosmos chain ID.

## Admission rule

Xitcoin is a permissioned-validator network.

Holding, receiving, staking or delegating XTC does not grant validator-admission authority. A validator may be created only when its operator address has been explicitly approved by the canonical on-chain authority and all staking, security and operational requirements are satisfied.

## Canonical testnet parameters

- Maximum validator and admission capacity: 258
- Initially approved validators: 4
- Additional validators currently announced: 0
- Protocol minimum self-delegation: 5,000,000 XTC
- Initial self-delegation of each core validator: 5,000,000 XTC
- Initial core validators:
  - Xitcoin Atlas
  - Xitcoin Borealis
  - Xitcoin Meridian
  - Xitcoin Zenith

The maximum is capacity, not a target count. Any expansion beyond the four initial validators requires separate review and authorization.

## Participation framework

The planning model contains:

- 193 reserved Member-State positions;
- 65 general validator positions.

These positions are future capacity only. They do not transfer funds, approve operators, activate validators or create automatic entitlements.

The planned Member-State allocation uses the UN population figure published for each Member State, without territorial consolidation (canonical dataset in xitcoin-xtc/testnets). It does not create additional positions.

## Authority and governance boundary

The approval list and its authority are blockchain state initialized in genesis. They are not read from a private server-side allowlist.

Only the canonical validator-admission authority can execute the defined approval and revocation actions during the current launch phase. The authority is controlled through the project's authorized custody process.

Token balances, staking balances, delegation weight and ordinary governance voting do not approve or revoke validators and do not override the admission authority. The technical presence of Cosmos governance infrastructure does not change this boundary.

Production custody, recovery and signer-change procedures must be documented and verified before mainnet.

## Required actions

- Approve: add a validator address to the on-chain approval list.
- Revoke: remove an address and deactivate the associated validator according to protocol rules.
- Protect: a revoked validator must not recreate or unjail itself without renewed approval.
- Audit: approvals, revocations and parameter updates must remain visible in blockchain state and transaction history.

## Enforcement in the node software

- Validator creation requires an approved operator, a self-delegation of at least 5,000,000 XTC and, after genesis, `min_self_delegation` of at least 5,000,000 XTC, so the staking module keeps enforcing the minimum for the life of the validator.
- Keep the self-delegation above `min_self_delegation`. A slash lowers the self-delegation; if it falls below `min_self_delegation`, the staking module refuses `MsgUnjail` until the operator adds stake. With the downtime slash of 0.01 %, a validator created with exactly 5,000,000 XTC and `min_self_delegation` 5,000,000 XTC could not unjail after one downtime jailing (measured on the `xitcoin-testnet-pq-1` rehearsal with a 1 % slash: 4,950,000 XTC left, unjail refused until 50,000 XTC were added). Therefore:
  - genesis validators self-delegate 5,000,000 XTC with `min_self_delegation` 4,900,000 XTC (2 % headroom; `scripts/verify-xitcoin-mainnet-genesis.py` requires these values; the admission check of `min_self_delegation` does not apply at genesis);
  - validators created after genesis must set `min_self_delegation` to at least 5,000,000 XTC and should self-delegate at least 5,100,000 XTC;
  - every operator keeps a small liquid balance on its operator account to pay the fees of `MsgUnjail` and other operations.
- `MsgCreateValidator` and `MsgUnjail` must be signed by the operator itself. They are rejected inside an authz `MsgExec` at any depth, including a self-granted one, and grants for them are rejected.
- The checks also run inside the staking module (staking hook) and in front of the staking and slashing precompiles, which are inactive on the testnet.
- A revoked validator cannot unjail through any of these paths.

Releases before this change checked only top-level messages; see the security review of 2026-11-21 in `docs/`.

## Consensus keys

Mainnet validators use ML-DSA-65 consensus keys (post-quantum, NIST FIPS 204)
from genesis: the mainnet genesis accepts no other key type
(`consensus.params.validator.pub_key_types = ["ml_dsa_65"]`), and
`scripts/verify-xitcoin-mainnet-genesis.py` rejects a candidate that differs.
Key generation, Cosmos-KMS remote signing, key rotation and the block size
impact are described in
[docs/validator-consensus-keys.md](docs/validator-consensus-keys.md).

The active testnet `xitcoin-testnet-v2-1` still uses ed25519 validator keys.
`xitcoin-testnet-pq-1` uses ML-DSA-65 validator keys from genesis and
rehearses the mainnet launch; see [docs/testnet-pq.md](docs/testnet-pq.md).

## Downtime and slashing

The mainnet and `xitcoin-testnet-pq-1` genesis use the Cosmos Hub slashing
values: `signed_blocks_window` 10,000, `min_signed_per_window` 0.05,
`slash_fraction_downtime` 0.0001, `downtime_jail_duration` 600s and
`slash_fraction_double_sign` 0.05 (double signing also tombstones the
validator). A validator is jailed only after missing 95 % of the last 10,000
blocks (about 15 hours), so routine maintenance never jails it; with four
validators, one jailed validator plus one more outage would otherwise halt
the chain. `scripts/verify-xitcoin-mainnet-genesis.py` requires these values.

## Mandatory validation

1. Reject an unapproved `CreateValidator` transaction.
2. Accept an approved `CreateValidator` transaction.
3. Confirm that revocation deactivates the affected validator.
4. Confirm that a revoked validator cannot recreate or unjail itself.
5. Confirm identical state transitions across nodes using the same genesis.
6. Confirm maximum-capacity and minimum-self-delegation enforcement.
7. Retain transaction hashes and release-specific evidence.

## Current release status

Xitcoin Testnet is publicly active as a four-validator canonical testnet network. Its technical Cosmos chain ID is `xitcoin-testnet-v2-1`. Consensus, peer connectivity, binary identity, genesis identity, Cosmos transactions, EVM transactions and the public interfaces have been validated.

Cosmos and EVM transaction validation and the coordinated public endpoint verification were completed against the active V2 network on 2026-09-02. The published endpoints serve that canonical network.
