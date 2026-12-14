# Xitchain Testnet (`xitcoin-testnet-pq-1`)

`xitcoin-testnet-pq-1` is the active public test network, one whose validators sign with
ML-DSA-65 consensus keys from the first block. Its genesis is built and
checked with the rules of the mainnet genesis, so its launch rehearses the
mainnet launch. It started on 2026-12-11 and replaced `xitcoin-testnet-v2-1`,
whose validators used ed25519 keys and which was retired on 2026-12-12.

## Identity

| | Value |
|---|---|
| Cosmos chain ID | `xitcoin-testnet-pq-1` |
| EVM chain ID | `101090` (`0x18ae2`) |
| Native denom | `axtc` (18 decimals, symbol XTC) |
| Validator consensus keys | `pub_key_types = ["ml_dsa_65"]` only |
| Administrative authority (x/upgrade, x/bridge, validator admission, validator incentives) | 2-of-3 multisig `xtc14eyqufw6lmaz9zc36zmr76srz9j8kram6j8f03`, three keys distinct from the `xitcoin-testnet-v2-1` multisig |

The identity is compiled into the binary (`evmd/config/network.go`). A node
of this network refuses to start with another `evm.evm-chain-id`, and
`xitcoind init --chain-id xitcoin-testnet-pq-1` writes `101090` to
`app.toml`. The EVM chain ID differs from `xitcoin-testnet-v2-1` (101089) and
mainnet (101088), so an EVM transaction signed for one of them is refused
here. The node also refuses a genesis that keeps the `xitcoin-testnet-v2-1`
multisig as a module authority.

## Genesis rules

The genesis must pass:

```bash
python3 scripts/verify-xitcoin-mainnet-genesis.py --network testnet-pq \
  --genesis genesis.json --expected-bootstrap-xtc <supply in XTC>
```

`--network testnet-pq` applies every mainnet rule; only the network identity
differs: the chain ID, the bridge route fed by Cronos Testnet (`338`) with the
tXTC token `0x21c2B745302353DB64C7bbf5c67B13BdA5b1Da5c`, and the authority
above. In particular:

- four ML-DSA-65 gentxs (Atlas, Borealis, Meridian, Zenith) whose operators,
  consensus keys and signer keys are not those of `xitcoin-testnet-v2-1`;
- each genesis validator self-delegates 5,000,000 XTC with
  `min_self_delegation` 4,900,000 XTC (see
  [XITCOIN-VALIDATOR-ADMISSION.md](../XITCOIN-VALIDATOR-ADMISSION.md));
- slashing: `signed_blocks_window` 10,000, `min_signed_per_window` 0.05,
  `slash_fraction_downtime` 0.0001, `downtime_jail_duration` 600s,
  `slash_fraction_double_sign` 0.05 (double signing also tombstones);
- IBC closed (see [ibc-launch-policy.md](ibc-launch-policy.md));
- the bridge route present, disabled and paused, with `cronos_vault` and
  `cronos_asset` set (they cannot be set after genesis), commission 10 bps
  and at least 1 XTC outbound. The bridge opens later, as a separate step,
  with a Cronos Testnet vault deployed for this route.

The test fixture `scripts/testdata/xitcoin-testnet-pq-1-rehearsal-genesis.json`
is the genesis of the local 4-validator rehearsal (local test keys, a
stand-in vault address). It is not the network's genesis; the published
genesis is the one in the `networks` repository after the genesis ceremony.

## Slashing parameters

With four validators the chain stops when two are missing. The window of
`xitcoin-testnet-v2-1` (100 blocks, 50 %) jails a validator after about five
minutes of maintenance; a second outage then halts the chain. The values
above jail a validator only after it misses 95 % of the last 10,000 blocks
(about 15 hours at 5.3 seconds per block), cost 0.01 % of its stake, and
let it unjail after 10 minutes. Double signing keeps its 5 % penalty and
tombstones the validator.

## Disk

About 50 KB per block with four ML-DSA-65 validators before pruning; see
[validator-consensus-keys.md](validator-consensus-keys.md#measurements) for
the measurements and the pruning settings.
