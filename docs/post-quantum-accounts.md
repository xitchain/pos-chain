# Post-quantum accounts (ML-DSA-65)

Xitchain accepts Cosmos accounts whose key is **ML-DSA-65** (NIST FIPS 204),
in addition to the usual `eth_secp256k1` accounts. An ML-DSA-65 account is an
ordinary `xtc1…` address that holds XTC and signs **Cosmos transactions**
(bank sends, staking, governance, …).

What it is not:

- It is **not** an Ethereum account. Ethereum transactions
  (`MsgEthereumTx`, MetaMask, JSON-RPC) are still signed with secp256k1 by
  externally owned `0x…` accounts. The EVM has no ML-DSA externally owned
  accounts; a contract can verify ML-DSA-65 signatures itself through the
  [ML-DSA-65 verification precompile](../precompiles/mldsa65/README.md) at
  `0x0000000000000000000000000000000000000900`.
- Existing `eth_secp256k1` accounts are not converted. Funds move to a
  post-quantum account by an ordinary transfer to its `xtc1…` address.

## Create a key

```bash
xitcoind keys add my-pq-key --key-type ml_dsa_65
```

The key is derived from a BIP-39 mnemonic like any other key. Use a
**dedicated mnemonic** for ML-DSA-65 keys rather than one that already
controls secp256k1 accounts. Ledger devices do not support ML-DSA-65.

The public key type is `/cosmos.crypto.mldsa65.PubKey`, 1952 bytes. A
signature is 3309 bytes.

## Use it

Fund the address, then sign as usual:

```bash
xitcoind tx bank send my-pq-key xtc1… 1000000000000000000axtc --gas auto --gas-adjustment 1.3 --fees …
```

`--gas auto` is recommended, at least for the first transaction: it stores
the 1952-byte public key on the account and costs more than the following
ones.

## Gas

The ante handler charges, for each ML-DSA-65 signature, the larger of:

- `MlDsa65VerifyCost` = 21 000 gas (the same as a secp256k1 signature;
  ML-DSA-65 verification takes about 130 µs, of the same order as ECDSA
  recovery), and
- the `x/auth` parameter `sig_verify_cost_mldsa65` (750 by default), so
  governance can raise the price but not lower it below the floor.

The larger key and signature also cost transaction-size and storage gas.
Measured on a local devnet, a single-message bank send used about
**276 000 gas for the first transaction** of an ML-DSA-65 account and
**about 223 000 gas afterwards**, against about 101 000 gas for an
`eth_secp256k1` account. Fees are therefore roughly twice those of a
classic account.

## Limits

- Only Cosmos transactions. EVM transactions and EIP-712 signing stay
  secp256k1.
- Hardware wallets and browser wallets (Keplr, Leap, MetaMask) do not
  produce ML-DSA-65 signatures today; use the CLI keyring or a custom signer.
- IBC is closed at mainnet launch (see [IBC launch policy](ibc-launch-policy.md)).
