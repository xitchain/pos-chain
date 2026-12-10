# Xitcoin bridge hardening v3

Upgrade name: `xitcoin-bridge-hardening-v3`

This coordinated binary upgrade changes which `x/bridge` transactions are
valid and what they write, so every validator must switch binaries at the
same height. It raises the `x/bridge` consensus version from 1 to 2 (one
store migration), adds keys to the existing bridge store, and adds or
removes no store. Run the binary only from the upgrade height: none of the
rules below is gated by height.

## What changes

| Change | Before | After |
| --- | --- | --- |
| Daily limit | one bucket per UTC day shared by mints and burns | one bucket per direction, each limited by `daily_limit` |
| Outbound destination | zero and `0x…dEaD` refused | also the Cronos bridge vault and the Cronos XTC token contract (code 7, message now `invalid Cronos destination: the vault cannot pay this address`) |
| Guardian pause expiry | any future time | at most 24 hours after the block time |
| Guardian pause of a paused route | fails with code 17, pause ID not consumed | succeeds, changes nothing, consumes the pause ID, `already_paused = true` |
| Guardian pause and the stored configuration | failed if any configuration field failed validation | needs only a valid route ID and guardian address |
| Genesis | — | `outbound_daily_usage`, `processed_guardian_pauses`, `cronos_vault`, `cronos_asset` |
| Queries | — | `OutboundDailyUsage` (`/xitcoin/bridge/v1/outbound_daily_usage`, `xitcoind query bridge outbound-daily-usage`) |

No signed format changes: the attestation, control action and guardian pause
digests, the `update_route_config` payload hash and the outbound request ID
(`sourceBurnId`) are byte-for-byte the same, so the relayer's cross-check
vectors and approvals prepared before the upgrade stay valid (except a
guardian pause signed with an expiry more than 24 hours ahead, which is
refused until the block time comes within 24 hours of it).

## Store and migration

- `0x03 || sha256(route_id) || day` is now the inbound (mint) bucket.
- `0x0d || sha256(route_id) || day` is the new outbound (burn) bucket.
- `0x0e` holds the Cronos endpoints (JSON `{"vault":…,"asset":…}`).
- `0x06 || pause ID` (consumed guardian pauses) is unchanged, and now
  exported in genesis.

The module migration (`keeper.Migrate1to2`) cannot tell how much of the
shared bucket was minted and how much burned. It keeps the bucket as the
inbound usage and copies the bucket of the upgrade's UTC day into the
outbound bucket. For the rest of that day each direction counts from the
combined usage, never from less than its real usage; from the next UTC day
each direction has its full `daily_limit`.

On `xitcoin-testnet-v2-1` the handler then stores the Cronos Testnet
deployment as Cronos endpoints (vault
`0x1c94273C0b199b139D82da3786C9eCbE189D5919`, tXTC token
`0x21c2B745302353DB64C7bbf5c67B13BdA5b1Da5c`, from the `contracts`
repository `deployments/cronos-testnet.json`), only when the stored route is
`0x21121c16b53a726056a6683f00c7eb4da5501ce8a2abc8a4677e06f1e94b5cd9` fed by
Cronos chain `338` and no endpoints are stored. Check after the upgrade with
an export (`cronos_vault`, `cronos_asset`) or by reading store key `0x0e`.

## Clients

- `GET /xitcoin/bridge/v1/daily_usage` keeps exactly the same fields, so the
  relayer's strict response check still accepts it. `used_amount` and
  `remaining_amount` now describe inbound mints only, which is the limit an
  attestation submission is checked against.
- Burns have their own endpoint, `/xitcoin/bridge/v1/outbound_daily_usage`,
  in the same format.
- `MsgEmergencyPauseRoute` on a paused route now succeeds; tooling that
  treated code 17 as "already paused" sees success with the
  `bridge_route_paused` event attribute `already_paused = true`.
- A guardian pause must be signed with an expiry at most 24 hours ahead of
  the block time at which it will be submitted. Pre-signed emergency pauses
  with longer expiries can no longer be kept in reserve; sign them when
  needed.
- `MsgInitiateOutboundTransfer` to the vault or the XTC token contract fails
  with `ErrInvalidCronosDestination` (code 7) and burns nothing.

## Mainnet genesis

The mainnet genesis must set `cronos_asset` to the Cronos XTC contract
`0xE45FE733BC8617FA6DAC8437FC44B5FFFA949991` and `cronos_vault` to the
mainnet `CronosBridgeVault`: no message can set them later, only a chain
upgrade. The mainnet vault must therefore be deployed before the genesis is
finalized. `scripts/verify-xitcoin-mainnet-genesis.py` rejects a genesis
without them, any other asset, a vault that is malformed, zero, `0x…dEaD` or
the asset, and any pre-filled `outbound_daily_usage` or
`processed_guardian_pauses`.

## Genesis exported before the upgrade

A genesis exported by an earlier binary has only `daily_usage`, which counted
mints and burns together. Its import behaves like the store migration: the
value becomes the inbound usage and, when `outbound_daily_usage` is absent,
is also copied as the outbound usage of the same day.
