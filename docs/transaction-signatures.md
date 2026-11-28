# Transaction signatures

This page is for wallets, exchanges, explorers, relayers and other clients
that build or track Cosmos transactions on Xitcoin. It applies from the
`xitcoin-security-hardening-v2` upgrade (see the
[migration note](migrations/xitcoin-security-hardening-v2.md)). Ethereum
transactions sent through JSON-RPC (`MsgEthereumTx`) are not affected.

## Signature encoding of eth_secp256k1 keys

Xitcoin accounts use `/cosmos.evm.crypto.v1.ethsecp256k1.PubKey` keys. Every
signature of such a key in a Cosmos transaction, including each member
signature of a multisig, has exactly one accepted encoding:

| What was signed | Encoding | Produced by |
| --- | --- | --- |
| Keccak-256 of the sign bytes (`SIGN_MODE_DIRECT` `SignDoc`, or the `SIGN_MODE_LEGACY_AMINO_JSON` sign document) | 64 bytes `R \|\| S`, no `V` | Keplr, Leap and Cosmostation (`signDirect`, `signAmino`), CosmJS `StdSignature`s, Hermes, the `xitcoind` keyring (every `tx` command, `tx sign`, `tx multisign`, `genesis gentx`) |
| The EIP-712 typed data of the sign bytes | 65 bytes `R \|\| S \|\| V`, `V` = recovery ID + 27 (27 or 28) | `eth_signTypedData_v4` (MetaMask), the Ledger Ethereum app (`xitcoind --ledger`) |

`S` must be in the lower half of the curve order. An EIP-712 signature must
carry the `V` of the signing key: of the two candidate values only one is
accepted. A transaction therefore has one valid encoding and one transaction
hash.

Rejected, with code `4` (`sdk` `ErrUnauthorized`):

- a sign-bytes signature with a `V` byte appended, which is the form the
  `xitcoind` keyring produced before the upgrade: `signature 0: a 65-byte eth_secp256k1 signature must be an EIP-712 signature with V 27 or 28, got V 1: a signature over the sign bytes is 64 bytes (R || S), without V`;
- any other length: `eth_secp256k1 signature must be 64 bytes (R || S), or 65 bytes (R || S || V) for an EIP-712 signature, got …`;
- a high `S`, an EIP-712 signature without `V` or with the other `V`, or a sign-bytes signature with `V + 27` appended: `signature verification failed; …`.

A multisig member error names the member: `signature 0: multisig member 2: …`.
A multisig must carry exactly one signature per member marked in its bit
array, with no bit set past the last member and a canonically encoded
`MultiSignature`.
Keys of type `/cosmos.crypto.secp256k1.PubKey` keep the Cosmos SDK rule, which
is the same 64-byte form.

### Why

Before the upgrade the node accepted a sign-bytes signature both as 64 bytes
and as 65 bytes with any 65th byte, which it dropped unchecked. Anyone who saw
a broadcast transaction could re-wrap the same signed content with a `V`
byte added, changed or removed and broadcast it: a different `TxRaw` and
transaction hash, valid at the same sequence and paid by the original signer.
Whichever copy a proposer included first executed; the other failed with an
account sequence mismatch. A client that tracked its transaction by hash saw
it fail although its transfer had happened.

### What clients produce and what to change

- Keplr, Leap, Cosmostation, CosmJS-based signers and Hermes: no change.
  Their `signDirect` and `signAmino` results are 64 bytes.
- MetaMask and Ledger EIP-712 signatures: no change. Submit the 65 bytes that
  `eth_signTypedData_v4` returns. A client that rewrote `V` to 0 or 1 must
  add 27 back.
- `xitcoind`: use the release binary of the upgrade (or later). Its keyring
  signs Cosmos transactions with 64 bytes; `--ledger` keeps signing EIP-712.
  The new binary's signatures are also valid before the upgrade height.
  Transactions signed with an older `xitcoind` (65 bytes, `V` 0 or 1),
  including offline or partially signed multisig transactions, must be signed
  again if they are broadcast after the upgrade.
- Go clients: `ethsecp256k1.PrivKey.Sign` and the Cosmos SDK keyring return
  64 bytes. For an Ethereum signature use `PrivKey.SignRecoverable`, or
  `ethsecp256k1.RecoverableSignature` on a keyring signature. A client that
  signs with go-ethereum's `crypto.Sign` must drop the 65th byte.
- Other signers that return 65 bytes for a Cosmos transaction must drop the
  65th byte (`signature.slice(0, 64)`) before encoding the `TxRaw`, then
  compute the transaction hash from the final bytes.
- Off-chain verifiers that call `ethsecp256k1.PubKey.VerifySignature` (for
  example for ADR-036 messages) get the same rule.

## Tracking transactions

- For `SIGN_MODE_DIRECT` transactions of eth_secp256k1 keys, single or
  multisig, the transaction hash is now a stable identifier.
- `SIGN_MODE_LEGACY_AMINO_JSON` (used by Ledger and by `tx multisign`) signs
  a JSON rendering of the transaction, not its protobuf bytes
  ([Cosmos SDK ADR-076](https://github.com/cosmos/cosmos-sdk/blob/main/docs/architecture/adr-076-tx-malleability.md)).
  The signatures themselves have one encoding, but a third party can still
  rewrite the body and auth info bytes without invalidating them: their
  protobuf encoding, the presence of a public key that the account already
  stores, and the removal of surplus multisig signatures when more members
  signed than the threshold. Track those transactions by signer and sequence
  (or by signature), not by hash alone, and treat an account sequence
  mismatch after a broadcast as "possibly included" until the sequence has
  been checked.

## Bridge transaction errors

A failed `x/bridge` transaction reports a registered code in codespace
`bridge`; see [bridge-architecture.md](bridge-architecture.md#error-codes).
