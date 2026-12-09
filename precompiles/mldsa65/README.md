# ML-DSA-65 Precompile

The ML-DSA-65 precompile verifies **ML-DSA-65** signatures (NIST FIPS 204,
security category 3) so that smart contracts can accept post-quantum
signatures, for example a smart-contract wallet controlled by an ML-DSA-65
key.

It verifies the same scheme as Cosmos `ml_dsa_65` account keys and CometBFT
`ml_dsa_65` validator keys: "pure" ML-DSA-65 with an **empty context string**,
public keys and signatures in their FIPS 204 encodings.

**It does not make Ethereum accounts post-quantum.** Externally owned `0x…`
accounts still sign Ethereum transactions with secp256k1 (ECDSA). A contract
that uses this precompile is protected by the ML-DSA-65 key it checks, but the
transaction that calls it is still sent and paid for by a secp256k1 account.

## Address

`0x0000000000000000000000000000000000000900`

This address is outside the Ethereum precompile range and the other Xitchain
precompiles (`0x…0100`, `0x…0400`, `0x…0800`–`0x…0807`).

## Interface

Like `ecrecover` and the P256 precompile, it takes raw input and has no
Solidity ABI. The library [`MLDSA65.sol`](MLDSA65.sol) wraps it.

### Input

| Offset | Length | Content |
| --- | --- | --- |
| 0 | 1952 | Public key |
| 1952 | 3309 | Signature |
| 5261 | any (may be 0) | Message |

### Output

32 bytes: `1` if the signature is valid, `0` otherwise. A short input or a
malformed public key also returns `0`. The precompile never reverts.

### Gas

`13 500 + 8 × ceil(len(message) / 32)`.

ML-DSA-65 verification takes about 140 µs on an Apple M1 Max, about 4.5 times
`ecrecover` (3 000 gas); the per-word term covers the SHAKE256 hashing of the
message. A direct call with a 15-byte message used 118 500 gas in total,
most of it the calldata of the 5.2 KB public key and signature. The example
wallet below spends about 199 000 gas per executed transfer.

## Relation to EIP-8051

[EIP-8051](https://eips.ethereum.org/EIPS/eip-8051) (draft) proposes ML-DSA
verification precompiles for Ethereum. It specifies ML-DSA-44 with an
expanded public key, which is not the key format of Cosmos `ml_dsa_65`
accounts. This precompile follows its style (raw input, 32-byte `1`/`0`
result, no revert) but uses ML-DSA-65, standard FIPS 204 keys and its own
address, so it does not collide with addresses EIP-8051 may take.

## Example: smart-contract wallet

[`MLDSA65Wallet.sol`](../testutil/contracts/MLDSA65Wallet.sol) is a minimal,
unaudited wallet that executes a call only if it carries a valid ML-DSA-65
signature of its owner over
`abi.encode(chainid, wallet, nonce, to, value, keccak256(data))`. Anyone may
relay the call. It is exercised end to end in
`tests/integration/precompiles/mldsa65`.

## Activation

The precompile is in `AvailableStaticPrecompiles`. A new genesis lists it in
`evm.params.active_static_precompiles`; the `xitcoin-sdk-v0.55` upgrade
activates it on an existing chain.
