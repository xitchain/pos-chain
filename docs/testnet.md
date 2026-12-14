# Xitchain Testnet

**Xitchain Testnet** is the public network name. Its active technical Cosmos Chain ID is `xitcoin-testnet-pq-1`. The retired `xitcoin-testnet-v2-1` and `xitcoin-testnet-1` generations are retained only for historical verification.

## Canonical identity

| Field | Value |
| --- | --- |
| Public name | Xitchain Testnet |
| Cosmos Chain ID | `xitcoin-testnet-pq-1` |
| EVM Chain ID | `101090` (`0x18ae2`) |
| Native asset | XTC |
| Atomic denomination | `axtc` |
| Decimals | 18 |
| Genesis time | `2026-12-11T17:37:00Z` |
| Genesis SHA-256 | `3b227971ce07f87c80bd1ef6ec08847ddaa9b47065ca4ffc24c467faf8ca9f2d` |
| Genesis supply | 477,000,000 XTC |

## Deployment state

The canonical four-validator testnet is publicly active since 2026-12-11. Its validators sign blocks with ML-DSA-65 keys from genesis; see [testnet-pq.md](testnet-pq.md).

## Public services

| Service | Endpoint |
| --- | --- |
| Cosmos RPC | `https://rpc-testnet.xitchain.com` |
| Cosmos REST API | `https://api-testnet.xitchain.com` |
| EVM JSON-RPC | `https://evm-rpc-testnet.xitchain.com` |
| Cosmos explorer | `https://explorer-testnet.xitchain.com` |
| EVM explorer | `https://evm-explorer-testnet.xitchain.com` |
| Faucet | `https://faucet-testnet.xitchain.com` |

The faucet sends 10 testnet XTC per accepted request. Address and IP windows are 24 hours, with at most three accepted requests per IP in that window. It spends from a finite 50,000,000 XTC genesis allocation and does not mint automatically.

## Validator and allocation policy

- Four initial validators: Atlas, Borealis, Meridian and Zenith.
- 5,000,000 XTC self-delegated by each validator through the four genesis transactions.
- 250,000 liquid XTC remaining per validator account after genesis initialization.
- Validator capacity and admission cap: 258.
- Genesis bank allocations: 386,000,000 XTC sovereign reserve; 50,000,000 XTC faucet; 20,000,000 XTC validator-incentives module; and 21,000,000 XTC across the four validator accounts before genesis transactions execute.
- Of the validator accounts' 21,000,000 XTC, 20,000,000 XTC is self-delegated and 1,000,000 XTC remains liquid.
- The bridge route to Cronos Testnet is in the genesis, disabled and paused. It was opened for tests on 2026-12-12 and carries only test tokens.

## Canonical genesis

The canonical genesis is published at [`networks/xitcoin-testnet-pq-1/genesis.json`](../networks/xitcoin-testnet-pq-1/genesis.json).

Verify it with:

```bash
cd networks/xitcoin-testnet-pq-1
sha256sum -c genesis.sha256
```

See [Testnet Status](testnet-status.md) for the deployment boundary and [Testnet Operations](testnet-operations.md) for verification commands.
