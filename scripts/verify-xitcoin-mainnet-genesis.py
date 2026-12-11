#!/usr/bin/env python3
"""Blocking validation for a candidate Xitcoin mainnet genesis."""

import argparse
import base64
import json
import re
from decimal import Decimal, InvalidOperation
from pathlib import Path


ATOMIC_PER_XTC = 10**18
MAX_SUPPLY_ATOMIC = 5_250_000_000 * ATOMIC_PER_XTC
# The Cronos XTC token contract (docs/bridge-architecture.md).
CRONOS_XTC_CONTRACT = "0xE45FE733BC8617FA6DAC8437FC44B5FFFA949991"
VALIDATOR_STAKE_ATOMIC = 5_000_000 * ATOMIC_PER_XTC
# The Xitcoin Testnet 2-of-3 administrative multisig. evmd/config/network.go
# refuses it as the mainnet authority; it must not appear in a mainnet genesis.
TESTNET_ADMINISTRATIVE_MULTISIG = "xtc1vza8zsgvrfwmve084ytd8xqdkkm7u9e5csctc2"
ETH_SECP256K1_PUBKEY = "/cosmos.evm.crypto.v1.ethsecp256k1.PubKey"
GENTX_SIGN_MODES = {"SIGN_MODE_DIRECT", "SIGN_MODE_LEGACY_AMINO_JSON"}
# Post-quantum validator consensus keys: ML-DSA-65 (FIPS 204) only, from
# genesis. CometBFT key type name and Cosmos SDK protobuf type of the key.
MLDSA65_KEY_TYPE = "ml_dsa_65"
MLDSA65_PUBKEY = "/cosmos.crypto.mldsa65.PubKey"
MLDSA65_PUBKEY_SIZE = 1952
# IBC precompiles (x/vm/types/precompiles.go): inactive while IBC is closed.
ICS20_PRECOMPILE = "0x0000000000000000000000000000000000000802"
ICS02_PRECOMPILE = "0x0000000000000000000000000000000000000807"
# x/staking key_rotation_fee (evmd.KeyRotationFeeXTC).
KEY_ROTATION_FEE_ATOMIC = 100 * 10**18
# Bridge commission (x/bridge/types/fees.go): 0.10 %, at least 1 XTC outbound,
# paid by the client to the fee collector.
BRIDGE_FEE_BPS = 10
BRIDGE_MIN_OUTBOUND_FEE_ATOMIC = 1 * ATOMIC_PER_XTC
EXPECTED_MONIKERS = {
    "Xitcoin Atlas",
    "Xitcoin Borealis",
    "Xitcoin Meridian",
    "Xitcoin Zenith",
}


def fail(message):
    raise AssertionError(message)


def require(mapping, *path):
    value = mapping
    for key in path:
        if not isinstance(value, dict) or key not in value:
            fail(f"missing genesis path: {'.'.join(path)}")
        value = value[key]
    return value


def parse_xtc(value):
    try:
        amount = Decimal(value)
    except InvalidOperation as exc:
        raise argparse.ArgumentTypeError("invalid XTC amount") from exc
    atomic = amount * ATOMIC_PER_XTC
    if amount <= 0 or atomic != atomic.to_integral_value():
        raise argparse.ArgumentTypeError(
            "amount must be positive with no more than 18 decimals"
        )
    return int(atomic)


def check_post_quantum_consensus(candidate):
    """Validators must use ML-DSA-65 consensus keys, and only those."""
    pub_key_types = require(
        candidate, "consensus", "params", "validator", "pub_key_types"
    )
    if pub_key_types != [MLDSA65_KEY_TYPE]:
        fail("consensus.params.validator.pub_key_types must be exactly [\"ml_dsa_65\"]")
    for gentx in require(candidate, "app_state", "genutil", "gen_txs"):
        for message in gentx["body"]["messages"]:
            pubkey = message.get("pubkey", {})
            if pubkey.get("@type") != MLDSA65_PUBKEY:
                fail("every genesis validator must use an ML-DSA-65 consensus key")
            try:
                key = base64.b64decode(pubkey.get("key", ""), validate=True)
            except ValueError:
                fail("genesis validator consensus key is not valid base64")
            if len(key) != MLDSA65_PUBKEY_SIZE:
                fail("genesis validator ML-DSA-65 consensus key must be 1952 bytes")
    fee = require(candidate, "app_state", "staking", "params", "key_rotation_fee")
    if fee != {"denom": "axtc", "amount": str(KEY_ROTATION_FEE_ATOMIC)}:
        fail("staking key_rotation_fee must be 100 XTC in axtc")


def check_ibc_closed(candidate):
    """IBC stays closed at launch.

    IBC light clients cannot verify headers signed with ML-DSA-65 consensus
    keys yet (Hermes relaying and the IBC Eureka Solidity light client break),
    so mainnet starts with no IBC client, connection or channel, no client
    type allowed (MsgCreateClient fails and any client would be
    Unauthorized), ICS-20 transfers disabled and the IBC precompiles inactive.
    Opening IBC later is an explicit parameter change by the IBC authority.
    """
    app = require(candidate, "app_state")
    ibc = require(app, "ibc")
    client = require(ibc, "client_genesis")
    for key in ("clients", "clients_consensus", "clients_metadata"):
        if client.get(key):
            fail(f"ibc.client_genesis.{key} must be empty: IBC is closed at launch")
    if require(client, "params", "allowed_clients") != []:
        fail("ibc client params.allowed_clients must be [] while IBC is closed")
    if client.get("create_localhost"):
        fail("ibc localhost client must not be created at genesis")
    if require(ibc, "connection_genesis").get("connections"):
        fail("ibc connections must be empty: IBC is closed at launch")
    channels = require(ibc, "channel_genesis")
    for key in ("channels", "commitments", "acknowledgements", "receipts"):
        if channels.get(key):
            fail(f"ibc.channel_genesis.{key} must be empty: IBC is closed at launch")
    if ibc.get("client_v2_genesis", {}).get("counterparty_infos"):
        fail("ibc v2 counterparties must be empty: IBC is closed at launch")
    for key, value in ibc.get("channel_v2_genesis", {}).items():
        if value:
            fail(f"ibc.channel_v2_genesis.{key} must be empty: IBC is closed at launch")
    transfer = require(app, "transfer")
    if require(transfer, "params") != {"send_enabled": False, "receive_enabled": False}:
        fail("ICS-20 send and receive must be disabled while IBC is closed")
    if transfer.get("denoms") or transfer.get("total_escrowed"):
        fail("ICS-20 must start with no IBC denoms or escrow")
    active = {
        address.lower()
        for address in require(app, "evm", "params", "active_static_precompiles")
    }
    if active & {ICS20_PRECOMPILE, ICS02_PRECOMPILE}:
        fail("ICS-20 and ICS-02 precompiles must be inactive while IBC is closed")


def load_json(path):
    return json.loads(path.read_text(encoding="utf-8"))


def collect_testnet_identities(testnet):
    app = require(testnet, "app_state")
    accounts = {
        account["address"] for account in require(app, "auth", "accounts")
    }
    operator_addresses = set()
    consensus_keys = set()
    signer_keys = set()
    for gentx in require(app, "genutil", "gen_txs"):
        message = gentx["body"]["messages"][0]
        operator_addresses.add(message["validator_address"])
        consensus_keys.add(message["pubkey"]["key"])
        for signer in gentx["auth_info"]["signer_infos"]:
            signer_keys.add(signer["public_key"]["key"])
    authority = require(app, "validator_admission", "authority")
    return accounts, operator_addresses, consensus_keys, signer_keys, authority


CRONOS_MAINNET_CHAIN_ID = "25"


def check_gentx_signatures(gentx):
    """Require the one signature encoding the node accepts for each signer.

    From xitcoin-security-hardening-v2 an eth_secp256k1 signature over the
    sign bytes (SIGN_MODE_DIRECT or SIGN_MODE_LEGACY_AMINO_JSON) is 64 bytes
    R || S, and an EIP-712 signature (Ledger) is 65 bytes R || S || V with
    V 27 or 28. A gentx signed by an older xitcoind (65 bytes, V 0 or 1) is
    rejected at InitChain, so it must be signed again before launch.
    """
    signer_infos = gentx["auth_info"]["signer_infos"]
    signatures = gentx["signatures"]
    if len(signatures) != len(signer_infos):
        fail("each gentx must carry one signature per signer")
    for signer, encoded in zip(signer_infos, signatures):
        if signer.get("public_key", {}).get("@type") != ETH_SECP256K1_PUBKEY:
            fail("gentx signers must use eth_secp256k1 keys")
        mode = signer.get("mode_info", {}).get("single", {}).get("mode")
        if mode not in GENTX_SIGN_MODES:
            fail("gentx signatures must use SIGN_MODE_DIRECT or SIGN_MODE_LEGACY_AMINO_JSON")
        signature = base64.b64decode(encoded, validate=True)
        if len(signature) == 64:
            continue
        if len(signature) == 65 and signature[64] in (27, 28):
            continue
        if len(signature) == 65 and signature[64] in (0, 1):
            fail("gentx signed by an xitcoind older than xitcoin-security-hardening-v2 "
                 "(65 bytes, V 0 or 1): sign it again with the release binary")
        fail(f"gentx signature must be 64 bytes, or 65 bytes with V 27 or 28 (EIP-712), got {len(signature)} bytes")


def validate_bridge(bridge, expected_bootstrap):
    """Bridge genesis: one paused, disabled route backed by the bootstrap.

    Genesis XTC is backed by the Cronos bootstrap reserve that the escrow
    moves into the vault. The chain lets holders burn (bridge out) only up to
    bridge.outstanding_amount, so it must equal the bootstrap exactly: zero
    would strand every genesis holder, more would let burns exceed the
    collateral. Nothing may be pre-consumed.
    """
    if bridge.get("paused") is not True:
        fail("bridge must be paused in the mainnet genesis")
    route = bridge.get("route_config")
    if not isinstance(route, dict):
        fail("bridge.route_config is required (paused requires a route)")
    if route.get("enabled") is not False:
        fail("bridge route must be disabled in the mainnet genesis")
    if route.get("source_chain_id") != CRONOS_MAINNET_CHAIN_ID:
        fail("bridge.route_config.source_chain_id must be Cronos mainnet (25)")
    try:
        outstanding = int(str(bridge.get("outstanding_amount", "")))
    except ValueError:
        fail("bridge.outstanding_amount must be a decimal integer")
    if outstanding != expected_bootstrap:
        fail("bridge.outstanding_amount must equal the Cronos bootstrap")
    try:
        max_outstanding = int(str(route.get("max_outstanding_amount", "")))
    except ValueError:
        fail("bridge.route_config.max_outstanding_amount must be a decimal integer")
    if max_outstanding < expected_bootstrap:
        fail("bridge max_outstanding_amount is below the Cronos bootstrap")
    if bridge.get("processed_source_deposits"):
        fail("bridge must not start with processed source deposits")
    if bridge.get("control_nonce", 0) != 0 or bridge.get("outbound_nonce", 0) != 0:
        fail("bridge control and outbound nonces must start at zero")
    if (bridge.get("attestation_records") or bridge.get("outbound_transfers") or bridge.get("daily_usage")
            or bridge.get("outbound_daily_usage")):
        fail("bridge must not start with transfer records or daily usage")
    # The chain refuses these two addresses as outbound destinations (a
    # release to them can never succeed). No message can set them after
    # genesis, only a chain upgrade, so the mainnet genesis must carry both.
    asset = bridge.get("cronos_asset")
    if not isinstance(asset, str) or asset.lower() != CRONOS_XTC_CONTRACT.lower():
        fail("bridge.cronos_asset is required and must be the Cronos XTC contract")
    vault = bridge.get("cronos_vault")
    if (not isinstance(vault, str) or not re.fullmatch(r"0x[0-9a-fA-F]{40}", vault)
            or int(vault, 16) in (0, 0xdead) or vault.lower() == asset.lower()):
        fail("bridge.cronos_vault is required and must be the address of the Cronos bridge vault")
    if bridge.get("processed_guardian_pauses"):
        fail("bridge must not start with processed guardian pauses")
    if bridge.get("signer_set_version", 1) != 1:
        fail("bridge signer set version must start at 1")
    # Every transfer pays the commission from the first block. The chain
    # refuses a module or blocked collector when it imports the genesis.
    fees = bridge.get("fee_params")
    if not isinstance(fees, dict) or set(fees) - {"fee_bps", "min_outbound_fee", "fee_collector"}:
        fail("bridge.fee_params is required (fee_bps, min_outbound_fee, fee_collector)")
    if fees.get("fee_bps") != BRIDGE_FEE_BPS:
        fail("bridge.fee_params.fee_bps must be 10 (0.10 %)")
    if fees.get("min_outbound_fee") != str(BRIDGE_MIN_OUTBOUND_FEE_ATOMIC):
        fail("bridge.fee_params.min_outbound_fee must be 1 XTC in axtc")
    if bridge.get("outbound_fee_escrows"):
        fail("bridge must not start with held outbound commissions (outbound_fee_escrows)")
    collector = fees.get("fee_collector")
    if (not isinstance(collector, str) or not re.fullmatch(r"xtc1[02-9ac-hj-np-z]{38}", collector)
            or collector == TESTNET_ADMINISTRATIVE_MULTISIG):
        fail("bridge.fee_params.fee_collector must be a mainnet xtc1 account")


def validate(candidate, testnet, expected_bootstrap):
    if candidate.get("chain_id") != "xitcoin":
        fail("mainnet Cosmos chain ID must be xitcoin")
    if candidate.get("initial_height") != 1:
        fail("mainnet must start at height 1")
    if not candidate.get("genesis_time"):
        fail("genesis_time is required")

    serialized = json.dumps(candidate, sort_keys=True)
    if "xitcoin-testnet" in serialized:
        fail("testnet identity remains in candidate genesis")
    if TESTNET_ADMINISTRATIVE_MULTISIG in serialized:
        fail("candidate genesis contains the testnet administrative multisig")

    check_post_quantum_consensus(candidate)
    check_ibc_closed(candidate)

    app = require(candidate, "app_state")
    validate_bridge(require(app, "bridge"), expected_bootstrap)

    for path in (
        ("evm", "params", "evm_denom"),
        ("evm", "params", "extended_denom_options", "extended_denom"),
        ("staking", "params", "bond_denom"),
        ("mint", "params", "mint_denom"),
    ):
        if require(app, *path) != "axtc":
            fail(f"{'.'.join(path)} must be axtc")

    mint = require(app, "mint")
    for key in ("inflation", "annual_provisions"):
        if Decimal(require(mint, "minter", key)) != 0:
            fail(f"mint.minter.{key} must be zero")
    for key in ("inflation_rate_change", "inflation_max", "inflation_min"):
        if Decimal(require(mint, "params", key)) != 0:
            fail(f"mint.params.{key} must be zero")
    if int(require(mint, "params", "max_supply")) != MAX_SUPPLY_ATOMIC:
        fail("max supply must be 5,250,000,000 XTC")

    bank = require(app, "bank")
    supply = require(bank, "supply")
    if supply != [{"denom": "axtc", "amount": str(expected_bootstrap)}]:
        fail("declared initial supply must exactly equal the Cronos bootstrap")

    balances = require(bank, "balances")
    balance_total = 0
    balance_addresses = set()
    for balance in balances:
        address = balance["address"]
        if address in balance_addresses:
            fail(f"duplicate bank balance: {address}")
        balance_addresses.add(address)
        coins = balance["coins"]
        if len(coins) != 1 or coins[0]["denom"] != "axtc":
            fail(f"unexpected bank coin set for {address}")
        amount = int(coins[0]["amount"])
        if amount <= 0:
            fail(f"non-positive balance for {address}")
        balance_total += amount
    if balance_total != expected_bootstrap:
        fail("sum(bank balances) does not equal the Cronos bootstrap")

    metadata = require(bank, "denom_metadata")
    if len(metadata) != 1:
        fail("exactly one native denomination metadata record is required")
    native = metadata[0]
    if (native.get("base"), native.get("display"), native.get("symbol")) != (
        "axtc",
        "xtc",
        "XTC",
    ):
        fail("native denomination metadata is inconsistent")
    units = {unit["denom"]: unit["exponent"] for unit in native["denom_units"]}
    if units != {"axtc": 0, "xtc": 18}:
        fail("native denomination precision must be 18 decimals")

    (
        test_accounts,
        test_operators,
        test_consensus_keys,
        test_signer_keys,
        test_authority,
    ) = collect_testnet_identities(testnet)

    accounts = require(app, "auth", "accounts")
    account_addresses = {account["address"] for account in accounts}
    if account_addresses & test_accounts:
        fail("candidate reuses one or more testnet account addresses")

    gentxs = require(app, "genutil", "gen_txs")
    if len(gentxs) != 4:
        fail("mainnet must start with exactly four reviewed validator gentxs")

    monikers = set()
    operators = set()
    consensus_keys = set()
    signer_keys = set()
    delegated_total = 0
    for gentx in gentxs:
        messages = gentx["body"]["messages"]
        if len(messages) != 1:
            fail("each gentx must contain exactly one message")
        message = messages[0]
        if message.get("@type") != "/cosmos.staking.v1beta1.MsgCreateValidator":
            fail("unexpected gentx message type")
        monikers.add(message["description"]["moniker"])
        operators.add(message["validator_address"])
        consensus_keys.add(message["pubkey"]["key"])
        value = message["value"]
        if value != {"denom": "axtc", "amount": str(VALIDATOR_STAKE_ATOMIC)}:
            fail("every initial validator must self-delegate exactly 5,000,000 XTC")
        if message["min_self_delegation"] != str(VALIDATOR_STAKE_ATOMIC):
            fail("validator minimum self-delegation is inconsistent")
        delegated_total += int(value["amount"])
        for signer in gentx["auth_info"]["signer_infos"]:
            signer_keys.add(signer["public_key"]["key"])
        check_gentx_signatures(gentx)

    if monikers != EXPECTED_MONIKERS:
        fail("initial validator monikers do not match the reviewed set")
    if len(operators) != 4 or len(consensus_keys) != 4 or len(signer_keys) != 4:
        fail("validator identities are not distinct")
    if operators & test_operators:
        fail("candidate reuses testnet validator operator addresses")
    if consensus_keys & test_consensus_keys:
        fail("candidate reuses testnet consensus public keys")
    if signer_keys & test_signer_keys:
        fail("candidate reuses testnet gentx signer public keys")

    admission = require(app, "validator_admission")
    if set(admission["approved_validators"]) != operators:
        fail("validator-admission allowlist must exactly match the four gentxs")
    if admission["authority"] == test_authority:
        fail("candidate reuses the testnet validator-admission authority")
    for module in ("validator_admission", "validator_incentives"):
        authority = require(app, module, "authority")
        if not authority or authority in {test_authority, TESTNET_ADMINISTRATIVE_MULTISIG}:
            fail(f"{module}.authority must be the reviewed mainnet authority, not empty or the testnet multisig")
    if admission["minimum_self_delegation"] != f"{VALIDATOR_STAKE_ATOMIC}axtc":
        fail("validator-admission minimum self-delegation is inconsistent")

    if expected_bootstrap < delegated_total:
        fail("bootstrap amount is smaller than initial validator stake")

    return {
        "initial_supply_atomic": expected_bootstrap,
        "initial_validator_stake_atomic": delegated_total,
        "operational_balance_atomic": expected_bootstrap - delegated_total,
        "validators": sorted(monikers),
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--genesis", required=True, type=Path)
    parser.add_argument(
        "--expected-bootstrap-xtc", required=True, type=parse_xtc
    )
    parser.add_argument(
        "--testnet-genesis",
        type=Path,
        default=Path(__file__).resolve().parents[1]
        / "networks/xitcoin-testnet-v2-1/genesis.json",
    )
    args = parser.parse_args()

    result = validate(
        load_json(args.genesis),
        load_json(args.testnet_genesis),
        args.expected_bootstrap_xtc,
    )
    print(json.dumps(result, indent=2, sort_keys=True))
    print("mainnet_genesis_validation=OK")


if __name__ == "__main__":
    main()
