#!/usr/bin/env python3
"""Blocking validation for a candidate Xitcoin mainnet genesis.

`--network testnet-pq` applies the same rules to the genesis of
xitcoin-testnet-pq-1, the public test network that rehearses the mainnet
launch with ML-DSA-65 validators: only the network identity differs (chain
ID, Cronos Testnet 338 and its tXTC token, the 2-of-3 authority).
"""

import argparse
import base64
import json
import re
from dataclasses import dataclass
from decimal import Decimal, InvalidOperation
from pathlib import Path


ATOMIC_PER_XTC = 10**18
MAX_SUPPLY_ATOMIC = 5_250_000_000 * ATOMIC_PER_XTC
# The Cronos XTC token contract (docs/bridge-architecture.md).
CRONOS_XTC_CONTRACT = "0xE45FE733BC8617FA6DAC8437FC44B5FFFA949991"
VALIDATOR_STAKE_ATOMIC = 5_000_000 * ATOMIC_PER_XTC
# min_self_delegation of the genesis validators: below the 5,000,000 XTC
# self-stake, so that a downtime slash (0.01 %) or a double-sign slash that a
# validator survives never leaves its self-delegation under its own minimum.
# The staking module refuses MsgUnjail in that case; with min_self_delegation
# equal to the stake, any slash would lock the validator out until it bought
# more stake. 4,900,000 XTC leaves 2 % of headroom.
VALIDATOR_MIN_SELF_DELEGATION_ATOMIC = 4_900_000 * ATOMIC_PER_XTC
# x/validatoradmission minimum_self_delegation: the minimum self-delegation
# to create a validator, and the minimum min_self_delegation of a validator
# created after genesis (x/validatoradmission/policy.go).
ADMISSION_MINIMUM_SELF_DELEGATION_ATOMIC = 5_000_000 * ATOMIC_PER_XTC
# x/slashing parameters (Cosmos Hub values): a validator is jailed after
# missing 95 % of the last 10,000 blocks (about 15 hours at 5.3 s per block),
# loses 0.01 % for downtime and may unjail after 10 minutes; double signing
# costs 5 % and tombstones the validator (no unjail).
SLASHING_PARAMS = {
    "signed_blocks_window": 10_000,
    "min_signed_per_window": Decimal("0.05"),
    "downtime_jail_duration_seconds": 600,
    "slash_fraction_double_sign": Decimal("0.05"),
    "slash_fraction_downtime": Decimal("0.0001"),
}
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
# Community votes (evmd.CommunityVoteParams).
COMMUNITY_VOTE_PARAMS = {
    "min_deposit": [{"denom": "axtc", "amount": str(1_000 * ATOMIC_PER_XTC)}],
    "expedited_min_deposit": [{"denom": "axtc", "amount": str(5_000 * ATOMIC_PER_XTC)}],
    "voting_period": "604800s",
    "expedited_voting_period": "259200s",
    "min_initial_deposit_ratio": "1",
}
# Transaction fees and block size of mainnet. A floor price and a gas limit
# are both needed: with max_gas -1 the base fee only falls, down to free
# transactions. 10,000 gwei is 0.21 XTC for a plain transfer.
MIN_GAS_PRICE_ATOMIC = 10_000 * 10**9
BLOCK_MAX_GAS = 40_000_000
BLOCK_MAX_BYTES = 4 * 1024 * 1024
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


@dataclass(frozen=True)
class Network:
    """Identity of the network a candidate genesis is checked for."""

    name: str
    chain_id: str
    # EVM chain ID of the Cronos network that feeds the bridge route.
    cronos_chain_id: str
    # XTC token contract on that Cronos network (bridge.cronos_asset).
    cronos_xtc_contract: str
    # Bridge route ID: keccak256 of the route label. The Cronos vault, the
    # relayer and the genesis must all use it.
    bridge_route_id: str
    # Chain IDs of other networks that must not appear in the candidate.
    foreign_chain_ids: tuple
    # Published test networks (networks/<chain ID>/genesis.json) whose
    # accounts, keys and bridge identities must not be reused.
    compared_testnets: tuple
    # Expected administrative authority (validator_admission and
    # validator_incentives); it must match evmd/config/network.go.
    authority: str
    # Opening limits of the bridge route (per transfer, per day, outstanding)
    # in axtc, or None when the network does not fix them here.
    bridge_limits: tuple = None
    # Reviewed public addresses, or None when the network does not fix them
    # here: bridge signers, bridge guardian, commission account, and the
    # operator address of each validator moniker.
    bridge_signers: tuple = None
    bridge_guardian: str = None
    fee_collector: str = None
    operators: dict = None


MAINNET = Network(
    name="mainnet",
    chain_id="xitcoin",
    cronos_chain_id="25",
    cronos_xtc_contract=CRONOS_XTC_CONTRACT,
    bridge_route_id="0x06ea306c4bcbb00ceb2c987f7cc99800b5eef7b11990107f0a877f84811ff890",  # XTC:CRONOS:25:XITCOIN
    foreign_chain_ids=("xitcoin-testnet",),
    compared_testnets=("xitcoin-testnet-v2-1", "xitcoin-testnet-pq-1"),
    # Same values as the Cronos vault (xitcoin-xtc/contracts).
    bridge_limits=(1_500_000_000 * ATOMIC_PER_XTC, 1_500_000_000 * ATOMIC_PER_XTC, 5_250_000_000 * ATOMIC_PER_XTC),
    authority="xtc1gf5cxrt0qf8ct340cmtv7ze7lgyhavwdwkkavq",
    bridge_signers=(
        "0x37b298596c0A4F7038a2EA4B60f43E9f39E4Ec32",
        "0x46E246072fb4D248b189B766255A5eee9f6734c7",
        "0x63f64F0fc4174694Ab109DAd783c5c21fC27eda2",
    ),
    bridge_guardian="0xE28F7b97c49dB7aac5ad0374125E26A2520edd21",
    fee_collector="xtc1vtvg7qnmupdpv4ywjyvcqhs089zss837lgmh3y",
    operators={
        "Xitcoin Atlas": "xtcvaloper1t230nry9dzzk07jwnhzg6vy8c64ttu5xlgu5r8",
        "Xitcoin Borealis": "xtcvaloper1xex2qm5zap65fwv4t2ap94qtrymz5d3dwxc9z0",
        "Xitcoin Meridian": "xtcvaloper1fkgxp2p04ec7488jv3w3m96ae3e9f9ujzgjgg8",
        "Xitcoin Zenith": "xtcvaloper1x33q43xrlud0ca64kw6py6wpphxdy7l73t34nu",
    },
)
# xitcoin-testnet-pq-1 (evmd/config/network.go PQTestnet). Its genesis must
# not reuse anything of xitcoin-testnet-v2-1, which keeps running.
TESTNET_PQ = Network(
    name="testnet-pq",
    chain_id="xitcoin-testnet-pq-1",
    cronos_chain_id="338",
    cronos_xtc_contract="0x21c2B745302353DB64C7bbf5c67B13BdA5b1Da5c",
    bridge_route_id="0x1e886fc052308af260c6060c2064362760ece341f8ee0ca1f77d1b7f20dbc0e7",
    foreign_chain_ids=("xitcoin-testnet-v2-1", "xitcoin-testnet-1"),
    compared_testnets=("xitcoin-testnet-v2-1",),
    authority="xtc14eyqufw6lmaz9zc36zmr76srz9j8kram6j8f03",
)
NETWORKS = {network.name: network for network in (MAINNET, TESTNET_PQ)}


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


def check_community_votes(candidate):
    """Deposits and periods of community votes (evmd/community_votes.go)."""
    params = require(candidate, "app_state", "gov", "params")
    for name, expected in COMMUNITY_VOTE_PARAMS.items():
        value = params.get(name)
        if name == "min_initial_deposit_ratio":
            value = value and str(Decimal(value).normalize())
        if value != expected:
            fail(f"gov.params.{name} must be {expected}")


def check_fees_and_block_size(candidate):
    """Transactions are never free and blocks are bounded."""
    params = require(candidate, "app_state", "feemarket", "params")
    for name in ("min_gas_price", "base_fee"):
        if Decimal(params.get(name) or 0) != MIN_GAS_PRICE_ATOMIC:
            fail(f"feemarket.params.{name} must be {MIN_GAS_PRICE_ATOMIC} axtc")
    if params.get("no_base_fee") is not False or str(params.get("enable_height")) != "0":
        fail("feemarket base fee must be active from the first block")
    if (params.get("elasticity_multiplier"), params.get("base_fee_change_denominator")) != (2, 8):
        fail("feemarket elasticity_multiplier must be 2 and base_fee_change_denominator 8")
    if Decimal(params.get("min_gas_multiplier") or 0) != Decimal("0.5"):
        fail("feemarket.params.min_gas_multiplier must be 0.5")
    block = require(candidate, "consensus", "params", "block")
    expected = {"max_bytes": str(BLOCK_MAX_BYTES), "max_gas": str(BLOCK_MAX_GAS)}
    if block != expected:
        fail(f"consensus.params.block must be {expected}")
    if int(require(candidate, "consensus", "params", "evidence", "max_bytes")) > BLOCK_MAX_BYTES:
        fail("consensus evidence.max_bytes must fit in a block")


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


def account_address(account):
    """Address of a genesis auth account: a BaseAccount carries it directly,
    a ModuleAccount (for example validator_incentives) under base_account."""
    if "address" in account:
        return account["address"]
    base = account.get("base_account")
    if isinstance(base, dict) and "address" in base:
        return base["address"]
    fail("genesis auth account without an address")


def user_account_addresses(accounts):
    """Addresses of the accounts that belong to someone. Module accounts are
    excluded: their address is derived from the module name, so it is the
    same on every network and is not a reused identity."""
    return {account_address(a) for a in accounts if "base_account" not in a or "name" not in a}


def collect_testnet_identities(testnet):
    app = require(testnet, "app_state")
    accounts = user_account_addresses(require(app, "auth", "accounts"))
    operator_addresses = set()
    consensus_keys = set()
    signer_keys = set()
    for gentx in require(app, "genutil", "gen_txs"):
        message = gentx["body"]["messages"][0]
        operator_addresses.add(message["validator_address"])
        consensus_keys.add(message["pubkey"]["key"])
        for signer in gentx["auth_info"]["signer_infos"]:
            signer_keys.add(signer["public_key"]["key"])
    authorities = {require(app, "validator_admission", "authority")}
    return (accounts, operator_addresses, consensus_keys, signer_keys, authorities,
            bridge_identities(app.get("bridge") or {}))


def merge_testnet_identities(testnets):
    if not testnets:
        fail("at least one testnet genesis is required for the comparison")
    return tuple(set().union(*sets) for sets in zip(*map(collect_testnet_identities, testnets)))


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


def check_slashing(candidate):
    """x/slashing must use the reviewed parameters (SLASHING_PARAMS).

    With 4 genesis validators the chain stops when 2 are missing. A short
    window (100 blocks, about 9 minutes) jailed a validator after 5 minutes of
    maintenance; one jailed validator plus one more outage then halted the
    network. The Cosmos Hub values give 15 hours before jailing, a 0.01 %
    downtime penalty and keep double signing at 5 % with tombstoning.
    """
    params = require(candidate, "app_state", "slashing", "params")
    expected = SLASHING_PARAMS
    try:
        window = int(params.get("signed_blocks_window", ""))
        min_signed = Decimal(params.get("min_signed_per_window", ""))
        double_sign = Decimal(params.get("slash_fraction_double_sign", ""))
        downtime = Decimal(params.get("slash_fraction_downtime", ""))
    except (ValueError, InvalidOperation):
        fail("slashing params must be numbers")
    jail = params.get("downtime_jail_duration", "")
    if window != expected["signed_blocks_window"]:
        fail("slashing.params.signed_blocks_window must be 10000")
    if min_signed != expected["min_signed_per_window"]:
        fail("slashing.params.min_signed_per_window must be 0.05")
    if downtime != expected["slash_fraction_downtime"]:
        fail("slashing.params.slash_fraction_downtime must be 0.0001")
    if double_sign != expected["slash_fraction_double_sign"]:
        fail("slashing.params.slash_fraction_double_sign must be 0.05")
    if jail != f"{expected['downtime_jail_duration_seconds']}s":
        fail("slashing.params.downtime_jail_duration must be 600s")


def bridge_identities(bridge):
    """Addresses and route ID that belong to one network only."""
    route = bridge.get("route_config") or {}
    values = [*(route.get("bridge_signers") or []), route.get("guardian"), route.get("route_id"),
              bridge.get("cronos_vault"), (bridge.get("fee_params") or {}).get("fee_collector")]
    return {value.lower() for value in values if isinstance(value, str) and value}


def check_bridge_route(route, network):
    if route.get("route_id") != network.bridge_route_id:
        fail(f"bridge.route_config.route_id must be {network.bridge_route_id} on {network.name}")
    roles = [*(route.get("bridge_signers") or []), route.get("guardian")]
    if (len(roles) != 4 or any(not isinstance(role, str) or not re.fullmatch(r"0x[0-9a-fA-F]{40}", role)
                               or int(role, 16) in (0, 0xdead) for role in roles)
            or len({role.lower() for role in roles}) != 4):
        fail("bridge route must name three signers and a guardian, all distinct addresses")
    if network.bridge_signers is not None and (
            {role.lower() for role in roles[:3]} != {signer.lower() for signer in network.bridge_signers}):
        fail(f"bridge.route_config.bridge_signers must be the reviewed {network.name} signers")
    if network.bridge_guardian is not None and roles[3].lower() != network.bridge_guardian.lower():
        fail(f"bridge.route_config.guardian must be {network.bridge_guardian} on {network.name}")
    if network.bridge_limits is not None:
        names = ("max_transfer_amount", "daily_limit", "max_outstanding_amount")
        for name, value in zip(names, network.bridge_limits):
            if str(route.get(name)) != str(value):
                fail(f"bridge.route_config.{name} must be {value // ATOMIC_PER_XTC} XTC on {network.name}")


def validate_bridge(bridge, expected_bootstrap, network=MAINNET):
    """Bridge genesis: one paused, disabled route backed by the bootstrap.

    Genesis XTC is backed by the Cronos bootstrap reserve that the escrow
    moves into the vault. The chain lets holders burn (bridge out) only up to
    bridge.outstanding_amount, so it must equal the bootstrap exactly: zero
    would strand every genesis holder, more would let burns exceed the
    collateral. Nothing may be pre-consumed.
    """
    if bridge.get("paused") is not True:
        fail(f"bridge must be paused in the {network.name} genesis")
    route = bridge.get("route_config")
    if not isinstance(route, dict):
        fail("bridge.route_config is required (paused requires a route)")
    if route.get("enabled") is not False:
        fail(f"bridge route must be disabled in the {network.name} genesis")
    if route.get("source_chain_id") != network.cronos_chain_id:
        fail(f"bridge.route_config.source_chain_id must be {network.cronos_chain_id} on {network.name}")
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
    check_bridge_route(route, network)
    if bridge.get("processed_source_deposits"):
        fail("bridge must not start with processed source deposits")
    if bridge.get("control_nonce", 0) != 0 or bridge.get("outbound_nonce", 0) != 0:
        fail("bridge control and outbound nonces must start at zero")
    if (bridge.get("attestation_records") or bridge.get("outbound_transfers") or bridge.get("daily_usage")
            or bridge.get("outbound_daily_usage")):
        fail("bridge must not start with transfer records or daily usage")
    # The chain refuses these two addresses as outbound destinations (a
    # release to them can never succeed). No message can set them after
    # genesis, only a chain upgrade, so the genesis must carry both.
    asset = bridge.get("cronos_asset")
    if not isinstance(asset, str) or asset.lower() != network.cronos_xtc_contract.lower():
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
        fail(f"bridge.fee_params.fee_collector must be a {network.name} xtc1 account")
    if network.fee_collector is not None and collector != network.fee_collector:
        fail(f"bridge.fee_params.fee_collector must be {network.fee_collector} on {network.name}")


def validate(candidate, testnets, expected_bootstrap, network=MAINNET):
    if candidate.get("chain_id") != network.chain_id:
        fail(f"{network.name} Cosmos chain ID must be {network.chain_id}")
    if candidate.get("initial_height") != 1:
        fail(f"{network.name} must start at height 1")
    if not candidate.get("genesis_time"):
        fail("genesis_time is required")

    serialized = json.dumps(candidate, sort_keys=True)
    for foreign in network.foreign_chain_ids:
        if foreign in serialized:
            fail(f"another network's identity ({foreign}) remains in candidate genesis")
    if TESTNET_ADMINISTRATIVE_MULTISIG in serialized:
        fail("candidate genesis contains the testnet administrative multisig")

    check_post_quantum_consensus(candidate)
    check_ibc_closed(candidate)
    check_slashing(candidate)
    # xitcoin-testnet-pq-1 gets its terms from the upgrade, not its genesis.
    if network is MAINNET:
        check_community_votes(candidate)
        check_fees_and_block_size(candidate)

    app = require(candidate, "app_state")
    validate_bridge(require(app, "bridge"), expected_bootstrap, network)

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
        test_authorities,
        test_bridge,
    ) = merge_testnet_identities(testnets)

    if bridge_identities(require(app, "bridge")) & test_bridge:
        fail("candidate reuses a testnet bridge signer, guardian, vault, route or commission account")

    accounts = require(app, "auth", "accounts")
    account_addresses = user_account_addresses(accounts)
    if account_addresses & test_accounts:
        fail("candidate reuses one or more testnet account addresses")

    gentxs = require(app, "genutil", "gen_txs")
    if len(gentxs) != 4:
        fail(f"{network.name} must start with exactly four reviewed validator gentxs")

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
        if message["min_self_delegation"] != str(VALIDATOR_MIN_SELF_DELEGATION_ATOMIC):
            fail("every initial validator must set min_self_delegation to exactly 4,900,000 XTC "
                 "(below its 5,000,000 XTC self-delegation, so that a slash never prevents unjailing)")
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
    if network.operators is not None and any(
            network.operators[message["description"]["moniker"]] != message["validator_address"]
            for message in (gentx["body"]["messages"][0] for gentx in gentxs)):
        fail(f"a validator operator address is not the reviewed {network.name} address of its moniker")
    if consensus_keys & test_consensus_keys:
        fail("candidate reuses testnet consensus public keys")
    if signer_keys & test_signer_keys:
        fail("candidate reuses testnet gentx signer public keys")

    admission = require(app, "validator_admission")
    if set(admission["approved_validators"]) != operators:
        fail("validator-admission allowlist must exactly match the four gentxs")
    if admission["authority"] in test_authorities:
        fail("candidate reuses the testnet validator-admission authority")
    for module in ("validator_admission", "validator_incentives"):
        authority = require(app, module, "authority")
        if not authority or authority in test_authorities | {TESTNET_ADMINISTRATIVE_MULTISIG}:
            fail(f"{module}.authority must be the reviewed {network.name} authority, not empty or the testnet multisig")
        if authority != network.authority:
            fail(f"{module}.authority must be {network.authority} (evmd/config/network.go)")
    if admission["minimum_self_delegation"] != f"{ADMISSION_MINIMUM_SELF_DELEGATION_ATOMIC}axtc":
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
        "--network",
        choices=sorted(NETWORKS),
        default=MAINNET.name,
        help="network the genesis is for (default: mainnet)",
    )
    parser.add_argument(
        "--expected-bootstrap-xtc", required=True, type=parse_xtc
    )
    parser.add_argument(
        "--testnet-genesis",
        type=Path,
        action="append",
        help="testnet genesis to compare with, repeatable "
        "(default: every published testnet the network must not reuse)",
    )
    args = parser.parse_args()
    network = NETWORKS[args.network]
    published = Path(__file__).resolve().parents[1] / "networks"
    testnets = args.testnet_genesis or [
        published / chain_id / "genesis.json" for chain_id in network.compared_testnets]

    result = validate(
        load_json(args.genesis),
        [load_json(path) for path in testnets],
        args.expected_bootstrap_xtc,
        network,
    )
    print(json.dumps(result, indent=2, sort_keys=True))
    print(f"{args.network.replace('-', '_')}_genesis_validation=OK")


if __name__ == "__main__":
    main()
