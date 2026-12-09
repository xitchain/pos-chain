# IBC at mainnet launch: closed

Decision of 2026-12-09: Xitchain mainnet starts with IBC closed.

## Why

Mainnet validators sign blocks with ML-DSA-65 keys
([validator-consensus-keys.md](validator-consensus-keys.md)). IBC light
clients verify the counterparty chain's validator signatures, and today none
of them supports ML-DSA:

- the Hermes relayer cannot relay headers signed with ML-DSA;
- the IBC Eureka Solidity light client (IBC to Ethereum) cannot verify them.

The Cosmos SDK documentation therefore advises chains that use IBC not to
enable ML-DSA consensus keys yet. Xitchain chooses post-quantum validator keys
and keeps IBC closed until upstream IBC supports ML-DSA headers.

## What "closed" means

The IBC modules stay in the node (the code compiles and is tested), but the
mainnet genesis contains no IBC state and allows none to be created.
`scripts/verify-xitcoin-mainnet-genesis.py` (`check_ibc_closed`) rejects a
candidate genesis unless:

- there is no IBC client, consensus state, connection, channel, packet
  commitment, acknowledgement, receipt or IBC v2 (Eureka) counterparty;
- `ibc.client_genesis.params.allowed_clients` is `[]`: `MsgCreateClient`
  fails for every client type, and an existing client would be reported as
  `Unauthorized` (tested in `evmd/ibc_closed_test.go`);
- the localhost client is not created;
- ICS-20 `send_enabled` and `receive_enabled` are `false`, with no IBC denoms
  or escrow;
- the ICS-20 (`0x…0802`) and ICS-02 (`0x…0807`) precompiles are not in
  `active_static_precompiles`.

Devnets (`local_node.sh`, `evmd testnet init-files`) keep the upstream
defaults so the IBC code paths remain tested.

## Opening IBC later

When upstream IBC-Go, the relayers and the counterparty light clients support
ML-DSA-65 headers, the IBC parameter authority can open IBC without a new
genesis:

1. upgrade the node to a release with that support;
2. set `allowed_clients` (for example `["07-tendermint"]`) with an IBC client
   `MsgUpdateParams`;
3. enable ICS-20 with a transfer `MsgUpdateParams`, and activate the ICS-20
   and ICS-02 precompiles with an EVM `MsgUpdateParams` if needed;
4. create clients, connections and channels with a relayer that supports
   ML-DSA.

Each step is a separate, reviewed decision.
