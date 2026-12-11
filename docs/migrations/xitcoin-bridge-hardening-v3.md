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
| Commission | none | inbound `floor(amount * fee_bps / 10000)` out of the mint, to `fee_collector`; outbound `max(min_outbound_fee, floor(amount * fee_bps / 10000))` paid by the sender, the net amount burned and released, the commission held 7 days by the module, then paid to the current `fee_collector` by `MsgCollectOutboundFees` |
| Outbound amount not above the commission | — | refused, code 40 (`ErrAmountBelowFee`), nothing changes |
| Messages | — | `MsgUpdateFeeParams` (bridge authority only; code 41 `ErrInvalidFeeParams`), `MsgCollectOutboundFees` (anyone) |
| Genesis | — | `outbound_daily_usage`, `processed_guardian_pauses`, `cronos_vault`, `cronos_asset`, `fee_params`, `outbound_fee_escrows` |
| Queries | — | `OutboundDailyUsage` (`/xitcoin/bridge/v1/outbound_daily_usage`, `xitcoind query bridge outbound-daily-usage`), `FeeParams` (`/xitcoin/bridge/v1/fee_params`, `fee-params`), `Quote` (`/xitcoin/bridge/v1/quote/{direction}/{amount}`, `quote`) |

No signed format changes: the attestation, control action and guardian pause
digests, the `update_route_config` payload hash and the outbound request ID
(`sourceBurnId`) are byte-for-byte the same (outbound, the request ID now
hashes the net amount, which is also the event's `amount`), so the relayer's cross-check
vectors and approvals prepared before the upgrade stay valid (except a
guardian pause signed with an expiry more than 24 hours ahead, which is
refused until the block time comes within 24 hours of it).

## Store and migration

- `0x03 || sha256(route_id) || day` is now the inbound (mint) bucket.
- `0x0d || sha256(route_id) || day` is the new outbound (burn) bucket.
- `0x0e` holds the Cronos endpoints (JSON `{"vault":…,"asset":…}`).
- `0x06 || pause ID` (consumed guardian pauses) is unchanged, and now
  exported in genesis.
- `0x10 || matures_unix || request ID` holds each outbound commission until it is paid (JSON `OutboundFeeEscrow`: `request_id`, `fee`, `matures_unix`).
- `0x0f` holds the commission parameters (JSON `{"fee_bps":…,"min_outbound_fee":…,"fee_collector":…}`).
- `0x0b || request ID` (outbound records) gains `gross_amount` (9) and
  `fee_amount` (10); records written before the upgrade keep them empty.

The module migration (`keeper.Migrate1to2`) cannot tell how much of the
shared bucket was minted and how much burned. It keeps the bucket as the
inbound usage and copies the bucket of the upgrade's UTC day into the
outbound bucket. For the rest of that day each direction counts from the
combined usage, never from less than its real usage; from the next UTC day
each direction has its full `daily_limit`.

On `xitcoin-testnet-v2-1` the handler then stores the Cronos Testnet
deployment as Cronos endpoints (the new vault
`0x69eAc16c379e4b088E17cA5781490d59DEd6114F`, CREATE address of deployer
`0x58A4cC32983B6d99873dc55297315F4a57D76928` at nonce 9 on chain 338, which
the deployment ceremony refuses to miss; tXTC token
`0x21c2B745302353DB64C7bbf5c67B13BdA5b1Da5c`), only when the stored route is
`0x21121c16b53a726056a6683f00c7eb4da5501ce8a2abc8a4677e06f1e94b5cd9` fed by
Cronos chain `338` and no endpoints are stored. Check after the upgrade with
an export (`cronos_vault`, `cronos_asset`) or by reading store key `0x0e`.

On the same route the handler also sets the owner's limits
(`SetTestnetRouteLimits`):

| Field | Before | After |
| --- | --- | --- |
| `daily_limit` (each direction) | 500 XTC | 1,500,000,000 XTC (`1500000000000000000000000000`) |
| `max_transfer_amount` | 100 XTC | 1,500,000,000 XTC (no smaller per-transfer cap) |
| `max_outstanding_amount` | 1,000,000 XTC | 5,250,000,000 XTC (`5250000000000000000000000000`, the XTC maximum supply), kept if already higher |

Signers, guardian, route ID, source chain, enabled and paused state, nonces
and signer-set version are unchanged. Check with `xitcoind query bridge route`.
The Cronos vault has its own limits, set by its deployment.

On every chain the handler finally stores the default commission
(`SetBridgeFeeDefaults`): `fee_bps` 10 (0.10 %), `min_outbound_fee`
1 XTC, unless commission parameters are already stored. The collector
depends on the chain:

- `xitcoin-testnet-v2-1`: the testnet bridge's Xitcoin submitter,
  `xtc19ykatstnnlwmwkxcf3f63q0jykhuaq7lhzrsct` (test funds only).
- Any other chain: `evmd.BridgeFeeCollector`, a placeholder constant in
  `evmd/upgrade_bridge_hardening_v3.go`. **It must be set before a release
  for such a chain is built.** While it is empty, the handler fails before
  changing anything and the chain halts at the upgrade height. Mainnet
  sets `fee_params` in its genesis instead.

Check after the upgrade with `xitcoind query bridge fee-params`.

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
- Relayer and signers, outbound: `bridge_outbound_burned.amount` is now the
  **net** amount (burned on Xitcoin, hashed into `request_id`, to release
  on Cronos and to refund under `refundBurnId`). The event gains
  `gross_amount` (what the sender paid) and `fee` (the commission); the
  six existing attributes keep their names and formats. The vault releases
  exactly `amount`, never `gross_amount`.
- Inbound: `bridge_inbound_settled.amount` is still the attested (locked)
  amount and the attestation is signed over it unchanged; the event gains
  `fee` and `recipient_amount` (what the recipient received). The
  `AttestationRecord` is unchanged.
- The `OutboundTransfer` record gains `gross_amount` and `fee_amount`; a
  client that checks the exact set of fields must accept them.
- Wallets should call `Quote` before signing to show the commission, the
  net amount and `max_amount_today` ("today, at most X"); an outbound
  amount at or below the commission fails with code 40, one above the room
  with code 27 or 28, nothing lost.
- Outbound commissions are held by the bridge module for 7 days, then paid
  to the collector in force at payout time (event
  `bridge_outbound_fee_collected`) only by `MsgCollectOutboundFees`, which
  anyone can submit: the relayer or an operations timer must send it (for
  example daily). Bridge transfers never pay them. Xitcoin has no
  outbound refund path; the hold keeps the full paid amount recoverable by
  an upgrade during that time. Inbound, a deposit that is never minted pays
  no commission and its Cronos refund returns the full deposit.

## Mainnet genesis

The mainnet genesis must set `cronos_asset` to the Cronos XTC contract
`0xE45FE733BC8617FA6DAC8437FC44B5FFFA949991` and `cronos_vault` to the
mainnet `CronosBridgeVault`: no message can set them later, only a chain
upgrade. The mainnet vault must therefore be deployed before the genesis is
finalized. `scripts/verify-xitcoin-mainnet-genesis.py` rejects a genesis
without them, any other asset, a vault that is malformed, zero, `0x…dEaD` or
the asset, and any pre-filled `outbound_daily_usage` or
`processed_guardian_pauses`.

It must also start with no `outbound_fee_escrows`, and carry `fee_params` with `fee_bps` 10, `min_outbound_fee`
`1000000000000000000` and an `xtc1` `fee_collector`;
`scripts/verify-xitcoin-mainnet-genesis.py` rejects anything else, and the
chain refuses a module or blocked collector at import.

## Genesis exported before the upgrade

A genesis exported by an earlier binary has only `daily_usage`, which counted
mints and burns together. Its import behaves like the store migration: the
value becomes the inbound usage and, when `outbound_daily_usage` is absent,
is also copied as the outbound usage of the same day.
