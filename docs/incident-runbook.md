# Incident runbook

What to do when a server, a key or a release fails. Commands use the testnet
service name (`xitcoin-testnet-pq`) and home (`/var/lib/xitcoin-testnet-pq`).
The [drills](#drills) record what was rehearsed on `xitcoin-testnet-pq-1`.

Three rules apply to every incident:

1. **Never run the same validator key on two machines.** The chain punishes
   double signing with a 5 % slash and a permanent removal of the validator.
2. **Never stop two validators at once.** With four equal validators the chain
   needs three of them to produce blocks.
3. Work on a copy of the symptoms: save the service log before restarting.

## A validator stopped

The chain continues with three validators out of four. There is time to look:
a validator is jailed only after missing 95 % of 10,000 blocks, more than half
a day.

```bash
systemctl status xitcoin-testnet-pq
journalctl -u xitcoin-testnet-pq -n 200 --no-pager
df -h /var/lib
sudo systemctl start xitcoin-testnet-pq
```

The node catches up alone. It is back when `catching_up` is `false` and its
consensus address is in the last final commit.

If it was jailed, wait until it is synchronized and the jail period has passed
(10 minutes), then send `xitcoind tx slashing unjail` from the operator
account.

## A server is lost

The validator key is restored only when the old machine can no longer start:
destroyed, or its disk erased. If that is not certain, use
[A validator key is stolen or lost](#a-validator-key-is-stolen-or-lost).

1. Install the release binary on the new machine and check its checksum.
2. `xitcoind init` a new home, then replace `config/genesis.json` with the
   published one and check its SHA-256.
3. Set the peers, and in `config.toml`, section `[statesync]`: `enable = true`,
   two `rpc_servers`, and a `trust_height` and `trust_hash` read from a final
   block older than the last state snapshot:

   ```bash
   curl -fsS "https://rpc-testnet.xitchain.com/commit?height=<height>" |
     jq -r '.result.signed_header.commit.block_id.hash'
   ```

4. Start the node **with the new key made by `init`**. It restores the last
   snapshot and follows the chain as an ordinary node.
5. Compare its `app_hash` with the network at the same height.
6. Stop it, set `enable = false` in `[statesync]`, restore the validator's
   `priv_validator_key.json` and `node_key.json` from the offline encrypted
   backup, and keep the `data/priv_validator_state.json` of this node. Wait
   until the network is at least ten blocks past the last block signed by the
   old machine, then start. That state file is at height 0, because the key made
   by `init` never signed: the wait is the only protection against signing the
   same height twice.
7. Update the firewall and the peers of the other nodes if the address changed.

State snapshots come from the public node (`snapshot-interval = 2000` in
`app.toml`). To make one at once, stop that node and run the command **from its
home directory**; elsewhere it stops with a Go panic:

```bash
cd /var/lib/xitcoin-testnet-pq
sudo -u xitcoin-pq env HOME="$PWD" xitcoind snapshots export --home "$PWD"
```

## The public node is down

Blocks continue, but the RPC, the API, the explorers and the bridge services
wait. Restart it as above. The bridge resumes by itself; check that the
reconciler status is `ok` and that nothing is listed in `stalled`.

## The chain stopped

Fewer than three validators are signing. Do not reset any node and do not
restore any data directory.

1. Compare the height and the last log lines of the four validators.
2. Servers or network down: bring them back one at a time. Blocks resume when
   the third one returns.
3. Same height and the same error everywhere: it is a software fault. Stop,
   keep the four data directories, and prepare a corrected release.

## A validator key is stolen or lost

1. Stolen: stop the validator at once. The other three keep the chain running.
2. On a clean machine, create a new ML-DSA-65 key.
3. Rotate the consensus key with the operator account (`MsgRotateConsPubKey`,
   100 XTC, once per unbonding period; see
   [consensus keys](validator-consensus-keys.md#key-rotation)):

   ```bash
   xitcoind tx staking rotate-cons-pub-key \
     "$(xitcoind comet show-validator --home <new key home>)" --from <operator>
   ```

   A jailed validator cannot rotate its key: do this before it is jailed for
   downtime (about half a day).
4. Two blocks after the transaction the chain expects the new key. Stop the
   validator if it still runs, replace `priv_validator_key.json`, keep
   `data/priv_validator_state.json`, start, and destroy the old key.

If the **operator** key is stolen, the validator itself must be replaced
through [validator admission](validator-admission.md).

## Removing a validator

The admission authority can remove any validator at once; two of its three keys
sign. Prepare the transaction, have it signed by two members, then broadcast:

```bash
xitcoind tx validator-admission revoke-validator <xtcvaloper...> \
  --from <authority address> --generate-only > revoke.json
```

What happens:

- the validator is jailed and leaves the active set within a few blocks; its
  place is free for another operator;
- its operator cannot come back alone: `unjail` is refused until the authority
  sends `approve-validator`;
- nothing is taken from it or from its delegators. They can withdraw rewards,
  move their delegation or unbond as usual.

Count the remaining voting power first. With four equal validators, removing
one leaves three, and then **all three** must sign for blocks to continue.
Approve and start a replacement before removing a validator that still works.

To bring it back: `approve-validator` from the authority, then
`xitcoind tx slashing unjail` from the operator account.

The authority account pays its fees: it must hold some XTC before the removal.
For a planned removal, sign the approval and the `unjail` in advance, so that
the return does not wait for signatures.

## A bridge key is stolen or lost

- A signer: the guardian pauses if theft is suspected, then two signers
  approve the replacement with the
  [signer rotation procedure](https://github.com/xitchain/bridge-relayer/blob/main/docs/SIGNER_ROTATION.md).
- Two signers, the guardian or the recovery admin: follow the
  [vault runbook](https://github.com/xitcoin-xtc/contracts/blob/main/docs/BRIDGE_VAULT.md#runbook).

## Installing a release

Check the published checksum on every machine first.

- **Same consensus rules:** replace the binary on one validator at a time.
  Wait until it signs again before the next. The public node goes last.
- **New consensus rules:** schedule an upgrade height approved by the
  authority (`MsgSoftwareUpgrade`, two signatures of three). At that height
  every node logs `UPGRADE "<name>" NEEDED` and makes no more blocks, but its
  process keeps running: stop the service, replace the binary, start it. Blocks
  resume when the third validator runs the new binary. The old binary stops
  again at the same height. Rehearse it on the test network first.

## Drills

Rehearsed on `xitcoin-testnet-pq-1` on 2026-12-15:

| Case | Result |
|---|---|
| One validator stopped for 5 minutes | Blocks continued; alert in under 3 minutes; signing again within 40 seconds of the restart |
| Public node stopped for 4 minutes | Alert from the second host in about 3 minutes; the bridge resumed by itself |
| New node built from a state snapshot | Synchronized in 25 seconds, same `app_hash` as the network |
| Offline copies of the four validator keys | Each one opens and matches its validator |
| Validator removed by the authority (two signatures of three) | Out of the active set; ten blocks in 53 seconds with three validators; its own `unjail` refused in simulation |
| Approved again, then unjailed | Signing again 24 seconds after the `unjail`, stake unchanged, same `app_hash` on the five nodes, bridge balanced |
| Bridge signer replaced | Done on both sides; deposit and return completed with the new key |

Rehearsed on 2026-12-15 on a local network of four ML-DSA-65 validators, with
the same software and throwaway keys:

| Case | Result |
|---|---|
| Removal asked by another account, or with one signature of three | Refused |
| Validator removed by the authority | Out of the active set at once; blocks continued with three |
| Removed validator tries to unjail | Refused |
| Its delegator withdraws rewards, redelegates and unbonds | Accepted |
| Approved again, then unjailed | Signing again, same `app_hash` on the four nodes |
| Consensus key rotated | Signing with the new key 9 seconds after the restart |
| Server destroyed, validator key restored on a new home | State copied from the network in 20 seconds, same `app_hash`; signing again 11 seconds after the restart, no double signature |
| Upgrade height asked by another account, or with one signature of three | Refused |
| Upgrade height approved by two signatures | The four validators stopped at the planned height; the old binary refused to continue |
| New binary installed | Still waiting with two validators, blocks resumed with the third, same `app_hash` on the four nodes |

Rehearsed on 2026-12-15 on a local copy of the Cronos Testnet bridge vault,
with the approvals of two signer hosts:

| Case | Result |
|---|---|
| Vault reopened with one approval, before the one-hour delay, with an expired approval, or with one that was already used | Refused |
| Vault reopened with two approvals after the delay | Open |
| Guardian reopens during the delay | Open at once; the queued reopening is cancelled |

Not rehearsed yet on the public testnet: a key rotation, a destroyed server, an
upgrade height and a vault reopened by the signers.
