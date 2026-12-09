# Validator consensus keys: ML-DSA-65

Xitcoin validators sign blocks with **ML-DSA-65** consensus keys (NIST FIPS 204,
security category 3), a post-quantum signature scheme, from the first block of
mainnet. Support comes from Cosmos SDK v0.55 and CometBFT v0.40.

## What the chain accepts

The genesis parameter `consensus.params.validator.pub_key_types` lists the
consensus key types a validator may use, at creation and at key rotation.

| Network | `pub_key_types` | Reason |
|---|---|---|
| Mainnet (`xitcoin`) | `["ml_dsa_65"]` | Every genesis validator is ML-DSA-65, so ed25519 is not needed. Allowing it would let a validator join, or rotate, to a key that a quantum computer could forge. `scripts/verify-xitcoin-mainnet-genesis.py` rejects any other value. |
| Devnets (`local_node.sh`, `evmd testnet init-files`) | `["ml_dsa_65"]` by default | Same as mainnet. `CONSENSUS_KEY_ALGO=ed25519` (`local_node.sh`) or `--consensus-key-algo ed25519` (`init-files`) builds a classic devnet. |
| Testnet `xitcoin-testnet-v2-1` | `["ed25519"]` | Unchanged. Moving it to ML-DSA needs a new genesis or a governance change of the consensus params plus a key rotation of every validator; see "Testnet" below. |

Removing a key type that a bonded validator still uses halts the chain, so
`pub_key_types` is only ever extended on a live network, never reduced.

The node key (`node_key.json`, peer-to-peer identity) stays ed25519: CometBFT
only supports ed25519 there. It authenticates connections, not blocks.

## Size and disk cost

| | ed25519 | ML-DSA-65 |
|---|---|---|
| Public key | 32 bytes | 1,952 bytes |
| Signature | 64 bytes | 3,309 bytes |

Every block carries one commit signature per validator, so the cost grows with
the validator set, not with traffic. Measurements on a local 4-validator
devnet, empty blocks, are in the pull request that introduced ML-DSA-65
validators and in [Measurements](#measurements) below.

## Generate a consensus key

Use the Xitcoin node binary of the release (v0.55 stack or later). Older
binaries cannot read ML-DSA-65 keys.

```bash
xitcoind init <moniker> --chain-id xitcoin --consensus-key-algo ml_dsa_65 --home ~/.xitcoind
xitcoind comet show-validator --home ~/.xitcoind
```

`init` writes `config/priv_validator_key.json` with a
`cometbft/PrivKeyMlDsa65` private key and `cometbft/PubKeyMlDsa65` public key.
There is no mnemonic behind a consensus key: back up the key file itself, keep
it offline and encrypted, and never run two nodes that sign with the same key
(double signing is slashed and tombstoned).

`--consensus-key-algo ml_dsa_65` also replaces `pub_key_types` in the local
`genesis.json` with `["ml_dsa_65"]`. A validator joining mainnet replaces that
file with the published mainnet genesis anyway.

To create the genesis transaction (initial validators) or a post-genesis
validator, the operator account signs as usual (`eth_secp256k1` account key);
the consensus public key printed by `comet show-validator` is the ML-DSA-65
key:

```bash
xitcoind genesis gentx <operator-key> 5000000000000000000000000axtc \
  --chain-id xitcoin --home ~/.xitcoind
```

The validator must also be approved in x/validatoradmission
([XITCOIN-VALIDATOR-ADMISSION.md](../XITCOIN-VALIDATOR-ADMISSION.md)).

## Remote signing with Cosmos-KMS

[Cosmos-KMS](https://github.com/cosmos/kms) v1.0.0 (the successor of TMKMS,
which is deprecated) signs ML-DSA-65 consensus messages (`algorithm: mldsa65`)
with each of its backends: `file`, `pkcs11` and `awskms`. Its gRPC signer
service does not support ML-DSA-65; use the CometBFT privval connection.

AWS KMS can generate the key inside the KMS:

```bash
aws kms create-key --key-spec ML_DSA_65 --key-usage SIGN_VERIFY
aws kms create-alias --alias-name alias/xitcoin-validator --target-key-id <key-id>
```

`kms.yaml`:

```yaml
chains:
  - id: xitcoin
validators:
  - chain_id: xitcoin
    addr: tcp://<validator-node>:26659
    identity_key: identity.json
keys:
  - chain_ids: [xitcoin]
    backend: awskms
    algorithm: mldsa65
    key_id: alias/xitcoin-validator
    region: <region>
```

On the node, set `priv_validator_laddr = "tcp://0.0.0.0:26659"` in
`config.toml`. The first start of a new chain needs
`kms start --home <home> --allow-fresh-state xitcoin`; remove that flag
afterwards, so that a lost state file stops the signer instead of resetting
its double-signing protection.

Notes:

- A key created in a KMS or HSM is a new consensus key: register it with
  `gentx --pubkey` (new validator) or a key rotation, never by pointing an
  existing validator at it.
- The `file` backend keeps the key in plaintext on disk: development only.
- PKCS#11: Cosmos-KMS does not generate keys; the HSM must support ML-DSA-65
  and the key is provisioned with the vendor tooling. Check ML-DSA-65 support
  with the HSM vendor before choosing one; Ledger devices are not supported.

## Key rotation

Cosmos SDK v0.55 adds `MsgRotateConsPubKey`. A validator can rotate its
consensus key once per unbonding period and pays `key_rotation_fee`
(100 XTC on Xitcoin, burned). The new key must be of a type listed in
`pub_key_types`, so on mainnet it is ML-DSA-65.

## Testnet

`xitcoin-testnet-v2-1` was started with ed25519 validators. Moving it to
ML-DSA-65 is an operator decision with two options:

1. Relaunch with a new genesis built like the mainnet one
   (`pub_key_types = ["ml_dsa_65"]`, ML-DSA-65 gentxs). Every validator
   generates a new key with `--consensus-key-algo ml_dsa_65`.
2. Keep the chain: upgrade the binary (`xitcoin-sdk-v0.55` upgrade handler),
   add `ml_dsa_65` to `pub_key_types` with a consensus params update by the
   authority, rotate each validator to an ML-DSA-65 key, then remove
   `ed25519` once no bonded validator uses it.

## IBC

ML-DSA-65 consensus keys are not yet supported by IBC light clients (Hermes
cannot relay headers signed with ML-DSA, and the IBC Eureka Solidity light
client cannot verify them). Xitcoin therefore opens no IBC connection at
launch; see the post-quantum section of the [README](../README.md).

## Measurements

Local devnet (`evmd testnet init-files --validator-count 4 --single-host
--commit-timeout 1s`), 4 validators on one machine, empty blocks, heights 2
to 120, measured on 2026-12-09:

| | ed25519 | ML-DSA-65 |
|---|---|---|
| Commit signature (base64 in RPC) | 88 characters | 4,412 characters |
| Average block size | 906 bytes | 13,894 bytes |
| `blockstore.db` after 120 blocks | 332 KiB | 4,444 KiB |
| `state.db` after 120 blocks | 972 KiB | 2,360 KiB |
| `application.db` after 120 blocks | 2,124 KiB | 4,172 KiB |
| `cs.wal` after 120 blocks | 644 KiB | 9,224 KiB |

From these, a block costs about 522 bytes plus 96 bytes per validator with
ed25519, and plus 3,343 bytes per validator with ML-DSA-65. Estimates for
empty blocks every 6 seconds (5,256,000 blocks a year), block store only,
before pruning:

| Validators | ed25519 block | ML-DSA-65 block | ed25519 / year | ML-DSA-65 / year |
|---|---|---|---|---|
| 4 | 0.9 KB | 13.9 KB | 4.8 GB | 73 GB |
| 21 | 2.5 KB | 70.7 KB | 13 GB | 372 GB |
| 100 | 10.1 KB | 335 KB | 53 GB | 1.76 TB |
| 258 (admission capacity) | 25.3 KB | 863 KB | 133 GB | 4.5 TB |

Notes:

- Even with 258 validators a block stays far below the block size limit.
- `cs.wal` is the consensus write-ahead log; CometBFT rotates it and caps its
  total size, so it does not grow without bound.
- `application.db` grows faster because x/staking keeps the validator set of
  the last `historical_entries` blocks (10,000 by default), with their public
  keys; this is bounded by that parameter.
- Nodes that do not serve history can prune old blocks (`min-retain-blocks`
  in `app.toml`, pruning settings); archive nodes need the full figures above.
