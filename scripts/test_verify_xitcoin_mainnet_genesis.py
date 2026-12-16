"""Tests for the gentx signature, post-quantum and bridge checks of verify-xitcoin-mainnet-genesis.py.

Run with `python3 -m unittest scripts/test_verify_xitcoin_mainnet_genesis.py`
or `make test-scripts`.
"""

import base64
import importlib.util
import json
import re
import unittest
from pathlib import Path

SPEC = importlib.util.spec_from_file_location(
    "verify_xitcoin_mainnet_genesis",
    Path(__file__).with_name("verify-xitcoin-mainnet-genesis.py"),
)
VERIFY = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(VERIFY)


def gentx(signature, mode="SIGN_MODE_DIRECT", key_type=VERIFY.ETH_SECP256K1_PUBKEY):
    return {
        "auth_info": {"signer_infos": [{
            "public_key": {"@type": key_type, "key": "A" * 44},
            "mode_info": {"single": {"mode": mode}},
        }]},
        "signatures": [base64.b64encode(signature).decode()],
    }


class GentxSignatureTest(unittest.TestCase):
    def accepted(self, tx):
        VERIFY.check_gentx_signatures(tx)

    def rejected(self, tx, message):
        with self.assertRaises(AssertionError) as raised:
            VERIFY.check_gentx_signatures(tx)
        self.assertIn(message, str(raised.exception))

    def test_accepted_encodings(self):
        self.accepted(gentx(bytes(64)))
        self.accepted(gentx(bytes(64), mode="SIGN_MODE_LEGACY_AMINO_JSON"))
        for v in (27, 28):
            self.accepted(gentx(bytes(64) + bytes([v]), mode="SIGN_MODE_LEGACY_AMINO_JSON"))

    def test_pre_upgrade_keyring_signature(self):
        for v in (0, 1):
            self.rejected(gentx(bytes(64) + bytes([v])), "older than xitcoin-security-hardening-v2")

    def test_other_encodings(self):
        self.rejected(gentx(bytes(64) + bytes([2])), "got 65 bytes")
        self.rejected(gentx(bytes(63)), "got 63 bytes")
        self.rejected(gentx(bytes(66)), "got 66 bytes")

    def test_signer_shape(self):
        self.rejected(gentx(bytes(64), key_type="/cosmos.crypto.secp256k1.PubKey"), "eth_secp256k1 keys")
        self.rejected(gentx(bytes(64), mode="SIGN_MODE_TEXTUAL"), "SIGN_MODE_DIRECT or SIGN_MODE_LEGACY_AMINO_JSON")
        tx = gentx(bytes(64))
        tx["signatures"].append(tx["signatures"][0])
        self.rejected(tx, "one signature per signer")



def pq_genesis(pub_key_types=("ml_dsa_65",), key_type=VERIFY.MLDSA65_PUBKEY, key_size=1952,
               fee=None):
    message = {"pubkey": {"@type": key_type, "key": base64.b64encode(bytes(key_size)).decode()}}
    return {
        "consensus": {"params": {"validator": {"pub_key_types": list(pub_key_types)}}},
        "app_state": {
            "genutil": {"gen_txs": [{"body": {"messages": [message]}}]},
            "staking": {"params": {"key_rotation_fee": fee or {
                "denom": "axtc", "amount": str(100 * 10**18)}}},
        },
    }


class PostQuantumConsensusTest(unittest.TestCase):
    def rejected(self, genesis, message):
        with self.assertRaises(AssertionError) as raised:
            VERIFY.check_post_quantum_consensus(genesis)
        self.assertIn(message, str(raised.exception))

    def test_ml_dsa_only(self):
        VERIFY.check_post_quantum_consensus(pq_genesis())

    def test_pub_key_types(self):
        self.rejected(pq_genesis(pub_key_types=("ed25519",)), "pub_key_types")
        self.rejected(pq_genesis(pub_key_types=("ed25519", "ml_dsa_65")), "pub_key_types")
        self.rejected(pq_genesis(pub_key_types=()), "pub_key_types")

    def test_gentx_consensus_key(self):
        self.rejected(pq_genesis(key_type="/cosmos.crypto.ed25519.PubKey", key_size=32),
                      "ML-DSA-65 consensus key")
        self.rejected(pq_genesis(key_size=1951), "1952 bytes")

    def test_key_rotation_fee(self):
        self.rejected(pq_genesis(fee={"denom": "axtc", "amount": "1000000"}), "key_rotation_fee")
        self.rejected(pq_genesis(fee={"denom": "stake", "amount": str(100 * 10**18)}), "key_rotation_fee")


class CommunityVotesTest(unittest.TestCase):
    def genesis(self, **changes):
        return {"app_state": {"gov": {"params": {
            **VERIFY.COMMUNITY_VOTE_PARAMS, "min_initial_deposit_ratio": "1.000000000000000000", **changes}}}}

    def test_expected_terms(self):
        VERIFY.check_community_votes(self.genesis())

    def test_other_terms(self):
        for name, value in {"min_deposit": [{"denom": "axtc", "amount": "10000000"}],
                            "voting_period": "172800s",
                            "min_initial_deposit_ratio": "0.000000000000000000"}.items():
            with self.assertRaises(AssertionError) as raised:
                VERIFY.check_community_votes(self.genesis(**{name: value}))
            self.assertIn(name, str(raised.exception))


def closed_ibc_genesis():
    return {"app_state": {
        "ibc": {
            "client_genesis": {"clients": [], "clients_consensus": [], "clients_metadata": [],
                               "params": {"allowed_clients": []}, "create_localhost": False,
                               "next_client_sequence": "0"},
            "connection_genesis": {"connections": [], "client_connection_paths": []},
            "channel_genesis": {"channels": [], "acknowledgements": [], "commitments": [],
                                "receipts": [], "send_sequences": []},
            "client_v2_genesis": {"counterparty_infos": []},
            "channel_v2_genesis": {"acknowledgements": [], "commitments": [], "receipts": [],
                                   "async_packets": [], "send_sequences": []},
        },
        "transfer": {"port_id": "transfer", "denoms": [], "total_escrowed": [],
                     "params": {"send_enabled": False, "receive_enabled": False}},
        "evm": {"params": {"active_static_precompiles": [
            "0x0000000000000000000000000000000000000100",
            "0x0000000000000000000000000000000000000804",
        ]}},
    }}


class IBCClosedTest(unittest.TestCase):
    def rejected(self, genesis, message):
        with self.assertRaises(AssertionError) as raised:
            VERIFY.check_ibc_closed(genesis)
        self.assertIn(message, str(raised.exception))

    def test_closed(self):
        VERIFY.check_ibc_closed(closed_ibc_genesis())

    def test_allowed_clients(self):
        for allowed in (["*"], ["07-tendermint"]):
            genesis = closed_ibc_genesis()
            genesis["app_state"]["ibc"]["client_genesis"]["params"]["allowed_clients"] = allowed
            self.rejected(genesis, "allowed_clients")

    def test_no_client_connection_or_channel(self):
        genesis = closed_ibc_genesis()
        genesis["app_state"]["ibc"]["client_genesis"]["clients"] = [{"client_id": "07-tendermint-0"}]
        self.rejected(genesis, "client_genesis.clients")
        genesis = closed_ibc_genesis()
        genesis["app_state"]["ibc"]["connection_genesis"]["connections"] = [{"id": "connection-0"}]
        self.rejected(genesis, "connections")
        genesis = closed_ibc_genesis()
        genesis["app_state"]["ibc"]["channel_genesis"]["channels"] = [{"channel_id": "channel-0"}]
        self.rejected(genesis, "channel_genesis.channels")
        genesis = closed_ibc_genesis()
        genesis["app_state"]["ibc"]["client_v2_genesis"]["counterparty_infos"] = [{"client_id": "x"}]
        self.rejected(genesis, "counterparties")

    def test_transfer_disabled(self):
        genesis = closed_ibc_genesis()
        genesis["app_state"]["transfer"]["params"]["receive_enabled"] = True
        self.rejected(genesis, "ICS-20")

    def test_ibc_precompiles_inactive(self):
        for address in ("0x0000000000000000000000000000000000000802",
                        "0x0000000000000000000000000000000000000807"):
            genesis = closed_ibc_genesis()
            genesis["app_state"]["evm"]["params"]["active_static_precompiles"].append(address)
            self.rejected(genesis, "precompiles must be inactive")


MAINNET_VAULT = "0x1c94273C0b199b139D82da3786C9eCbE189D5919"
MAINNET_FEES = {"fee_bps": 10, "min_outbound_fee": "1000000000000000000",
                "fee_collector": VERIFY.MAINNET.fee_collector}


TESTNET_PQ_ROLES = ["0x6d1a4d2b90b3ea69d36c0231fe9d482ffeb1574e", "0x1a637ffcd288511005eacceb8cbbd180a8b23df2",
                    "0xc3eb94f8b7758dd132f61604a0827d034f69a569", "0xcb1674f8edd69b823bfabd735217adddfc911499"]


def route_config(network=None, **extra):
    network = network or VERIFY.MAINNET
    limits = network.bridge_limits or (1000, 1000, 1000)
    return {"enabled": False, "source_chain_id": network.cronos_chain_id, "route_id": network.bridge_route_id,
            "bridge_signers": list(VERIFY.MAINNET.bridge_signers), "guardian": VERIFY.MAINNET.bridge_guardian,
            "max_transfer_amount": str(limits[0]), "daily_limit": str(limits[1]),
            "max_outstanding_amount": str(limits[2]), **extra}


def bridge_genesis(**extra):
    bridge = {
        "paused": True, "outstanding_amount": "1000",
        "route_config": route_config(),
        "cronos_asset": VERIFY.CRONOS_XTC_CONTRACT, "cronos_vault": MAINNET_VAULT,
        "fee_params": dict(MAINNET_FEES),
    }
    bridge.update(extra)
    return {key: value for key, value in bridge.items() if value is not None}


class BridgeGenesisTest(unittest.TestCase):
    def rejected(self, bridge, message):
        with self.assertRaises(AssertionError) as raised:
            VERIFY.validate_bridge(bridge, 1000)
        self.assertIn(message, str(raised.exception))

    def test_cronos_endpoints(self):
        VERIFY.validate_bridge(bridge_genesis(), 1000)
        VERIFY.validate_bridge(bridge_genesis(cronos_asset=VERIFY.CRONOS_XTC_CONTRACT.lower()), 1000)
        for asset in (None, "", "0x21c2B745302353DB64C7bbf5c67B13BdA5b1Da5c", 7):
            self.rejected(bridge_genesis(cronos_asset=asset), "Cronos XTC contract")
        for vault in (None, "", "0x1234", " " + MAINNET_VAULT, "0x" + "0" * 40,
                      "0x000000000000000000000000000000000000dEaD", VERIFY.CRONOS_XTC_CONTRACT.lower(), 7):
            self.rejected(bridge_genesis(cronos_vault=vault), "Cronos bridge vault")

    def test_route(self):
        for change, message in (
            ({"route_id": VERIFY.TESTNET_PQ.bridge_route_id}, "route_id must be"),
            ({"route_id": None}, "route_id must be"),
            ({"guardian": VERIFY.MAINNET.bridge_signers[0]}, "all distinct"),
            ({"guardian": "0x" + "1" * 40}, "guardian must be 0xE28F"),
            ({"bridge_signers": [*VERIFY.MAINNET.bridge_signers[:2], "0x" + "1" * 40]}, "reviewed mainnet signers"),
            ({"bridge_signers": ["0x" + "1" * 40, "0x" + "2" * 40]}, "three signers"),
            ({"bridge_signers": None}, "three signers"),
            ({"guardian": "0x" + "0" * 40}, "all distinct"),
            ({"max_transfer_amount": "1"}, "max_transfer_amount must be 1500000000 XTC"),
            ({"daily_limit": "1"}, "daily_limit must be 1500000000 XTC"),
            ({"max_outstanding_amount": "1001"}, "max_outstanding_amount must be 5250000000 XTC"),
        ):
            self.rejected(bridge_genesis(route_config=route_config(**change)), message)

    def test_commission(self):
        VERIFY.validate_bridge(bridge_genesis(), 1000)
        self.rejected(bridge_genesis(fee_params=None), "fee_params is required")
        self.rejected(bridge_genesis(fee_params={**MAINNET_FEES, "extra": 1}), "fee_params is required")
        for bps in (0, 9, 11, 100, "10"):
            self.rejected(bridge_genesis(fee_params={**MAINNET_FEES, "fee_bps": bps}), "fee_bps must be 10")
        for minimum in (None, "0", "1", 10**18, "01000000000000000000"):
            self.rejected(bridge_genesis(fee_params={**MAINNET_FEES, "min_outbound_fee": minimum}), "1 XTC")
        for collector in (None, "", "cosmos1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqnrql8a", "0x" + "fe" * 20,
                          VERIFY.TESTNET_ADMINISTRATIVE_MULTISIG, "xtc1short", "xtc1" + "q" * 38):
            self.rejected(bridge_genesis(fee_params={**MAINNET_FEES, "fee_collector": collector}), "fee_collector")

    def test_nothing_pre_consumed(self):
        self.rejected(bridge_genesis(outbound_daily_usage={"utc_day": 1, "amount": "1"}), "daily usage")
        self.rejected(bridge_genesis(processed_guardian_pauses=["0x" + "ab" * 32]), "guardian pauses")
        self.rejected(bridge_genesis(outbound_fee_escrows=[
            {"request_id": "0x" + "ab" * 32, "fee": "1", "matures_unix": 1}]), "held outbound commissions")
        VERIFY.validate_bridge(bridge_genesis(outbound_fee_escrows=[]), 1000)



class AccountAddressTest(unittest.TestCase):
    def test_base_and_module_accounts(self):
        self.assertEqual(VERIFY.account_address({"@type": "/cosmos.auth.v1beta1.BaseAccount", "address": "xtc1a"}), "xtc1a")
        module = {"@type": "/cosmos.auth.v1beta1.ModuleAccount", "base_account": {"address": "xtc1m"},
                  "name": "validator_incentives", "permissions": []}
        self.assertEqual(VERIFY.account_address(module), "xtc1m")
        with self.assertRaises(AssertionError):
            VERIFY.account_address({"@type": "x"})

    def test_published_testnet_genesis_is_readable(self):
        # The default --testnet-genesis holds a ModuleAccount
        # (validator_incentives); reading it must not fail.
        path = Path(__file__).resolve().parents[1] / "networks/xitcoin-testnet-v2-1/genesis.json"
        if not path.exists():
            self.skipTest("networks submodule not checked out")
        accounts = VERIFY.collect_testnet_identities(VERIFY.load_json(path))[0]
        # Module accounts are the same on every network: not an identity.
        self.assertNotIn("xtc1zma26vmakzfumy95xfz4se9nm5j5365xsgk7zy", accounts)
        self.assertIn("xtc1c2xvgnshda5mmtvg9us88kq92965v4x20ac4hf", accounts)

    def test_module_accounts_are_not_reused_identities(self):
        module = {"base_account": {"address": "xtc1m"}, "name": "validator_incentives", "permissions": []}
        self.assertEqual(VERIFY.user_account_addresses([module, {"address": "xtc1a"}]), {"xtc1a"})


SLASHING_OK = {
    "signed_blocks_window": "10000",
    "min_signed_per_window": "0.050000000000000000",
    "downtime_jail_duration": "600s",
    "slash_fraction_double_sign": "0.050000000000000000",
    "slash_fraction_downtime": "0.000100000000000000",
}


def slashing_genesis(**changes):
    return {"app_state": {"slashing": {"params": {**SLASHING_OK, **changes}}}}


class SlashingTest(unittest.TestCase):
    def rejected(self, genesis, message):
        with self.assertRaises(AssertionError) as raised:
            VERIFY.check_slashing(genesis)
        self.assertIn(message, str(raised.exception))

    def test_reviewed_values(self):
        VERIFY.check_slashing(slashing_genesis())

    def test_other_values(self):
        # The xitcoin-testnet-v2-1 values jail after 5 minutes of downtime.
        self.rejected(slashing_genesis(signed_blocks_window="100"), "signed_blocks_window must be 10000")
        self.rejected(slashing_genesis(min_signed_per_window="0.5"), "min_signed_per_window must be 0.05")
        self.rejected(slashing_genesis(slash_fraction_downtime="0.01"), "slash_fraction_downtime must be 0.0001")
        self.rejected(slashing_genesis(slash_fraction_double_sign="0.01"), "slash_fraction_double_sign must be 0.05")
        self.rejected(slashing_genesis(downtime_jail_duration="60s"), "downtime_jail_duration must be 600s")
        self.rejected(slashing_genesis(signed_blocks_window="x"), "must be numbers")

    def test_unjail_headroom(self):
        # A downtime slash, and a double-sign slash, must leave the
        # self-delegation of a genesis validator at or above its
        # min_self_delegation, or MsgUnjail is refused.
        stake = VERIFY.VALIDATOR_STAKE_ATOMIC
        minimum = VERIFY.VALIDATOR_MIN_SELF_DELEGATION_ATOMIC
        self.assertLess(minimum, stake)
        after_downtime = stake - int(stake * VERIFY.SLASHING_PARAMS["slash_fraction_downtime"])
        self.assertGreaterEqual(after_downtime, minimum)
        after_double_sign = stake - int(stake * VERIFY.SLASHING_PARAMS["slash_fraction_double_sign"])
        # Double signing tombstones the validator: it can never unjail, so
        # only the downtime slash needs the headroom.
        self.assertLess(after_double_sign, minimum)


class TestnetReuseTest(unittest.TestCase):
    def test_every_testnet_is_compared(self):
        networks = Path(__file__).resolve().parents[1] / "networks"
        if not (networks / "xitcoin-testnet-pq-1/genesis.json").exists():
            self.skipTest("networks submodule not checked out")
        paths = [networks / chain_id / "genesis.json" for chain_id in VERIFY.MAINNET.compared_testnets]
        self.assertEqual(set(paths), set(networks.glob("*/genesis.json")) - {networks / "xitcoin-testnet-1/genesis.json"})
        merged = VERIFY.merge_testnet_identities([VERIFY.load_json(path) for path in paths])
        for path in paths:
            for one, every in zip(VERIFY.collect_testnet_identities(VERIFY.load_json(path)), merged):
                self.assertLessEqual(one, every)
        self.assertIn(VERIFY.TESTNET_PQ.authority, merged[4])
        self.assertIn(VERIFY.TESTNET_ADMINISTRATIVE_MULTISIG, merged[4])
        self.assertLessEqual(set(TESTNET_PQ_ROLES), merged[5])

    def test_no_testnet_is_refused(self):
        with self.assertRaises(AssertionError):
            VERIFY.merge_testnet_identities([])


class NetworkTest(unittest.TestCase):
    ROOT = Path(__file__).resolve().parents[1]

    def test_networks(self):
        self.assertEqual(set(VERIFY.NETWORKS), {"mainnet", "testnet-pq"})
        self.assertEqual(VERIFY.MAINNET.chain_id, "xitcoin")
        self.assertEqual(VERIFY.MAINNET.cronos_chain_id, "25")
        self.assertEqual(VERIFY.TESTNET_PQ.cronos_chain_id, "338")

    def test_networks_match_node_configuration(self):
        # The verifier and evmd/config/network.go must agree on the identity
        # and the authority of each network.
        source = (self.ROOT / "evmd/config/network.go").read_text()
        for prefix, network in (("PQTestnet", VERIFY.TESTNET_PQ), ("Mainnet", VERIFY.MAINNET)):
            chain_id = re.search(rf'\b{prefix}CosmosChainID\s*=\s*"([^"]+)"', source).group(1)
            authority = re.search(rf'\b{prefix}AdministrativeMultisigAddress\s*=\s*"([^"]+)"', source).group(1)
            self.assertEqual(network.chain_id, chain_id)
            self.assertEqual(network.authority, authority)
            self.assertNotEqual(authority, VERIFY.TESTNET_ADMINISTRATIVE_MULTISIG)
        self.assertNotEqual(VERIFY.MAINNET.authority, VERIFY.TESTNET_PQ.authority)

    def test_mainnet_addresses(self):
        mainnet = VERIFY.MAINNET
        self.assertEqual(set(mainnet.operators), VERIFY.EXPECTED_MONIKERS)
        self.assertEqual(len(set(mainnet.operators.values())), 4)
        roles = {role.lower() for role in (*mainnet.bridge_signers, mainnet.bridge_guardian)}
        self.assertEqual(len(roles), 4)
        self.assertFalse(roles & set(TESTNET_PQ_ROLES))

    def test_bridge_follows_network(self):
        pq = bridge_genesis(route_config=route_config(VERIFY.TESTNET_PQ),
                            cronos_asset=VERIFY.TESTNET_PQ.cronos_xtc_contract)
        VERIFY.validate_bridge(pq, 1000, VERIFY.TESTNET_PQ)
        with self.assertRaises(AssertionError) as raised:
            VERIFY.validate_bridge(pq, 1000)
        self.assertIn("source_chain_id must be 25", str(raised.exception))
        with self.assertRaises(AssertionError) as raised:
            VERIFY.validate_bridge(bridge_genesis(), 1000, VERIFY.TESTNET_PQ)
        self.assertIn("source_chain_id must be 338", str(raised.exception))


REHEARSAL = Path(__file__).resolve().parent / "testdata/xitcoin-testnet-pq-1-rehearsal-genesis.json"
TESTNET_V2 = Path(__file__).resolve().parents[1] / "networks/xitcoin-testnet-v2-1/genesis.json"
REHEARSAL_BOOTSTRAP = 477_000_000 * VERIFY.ATOMIC_PER_XTC


class RehearsalGenesisTest(unittest.TestCase):
    """End to end: the genesis of the local 4-validator ML-DSA-65 rehearsal
    of xitcoin-testnet-pq-1, built with init, gentx and collect-gentxs."""

    def setUp(self):
        if not TESTNET_V2.exists():
            self.skipTest("networks submodule not checked out")
        self.candidate = VERIFY.load_json(REHEARSAL)
        # The rehearsal used a throwaway route.
        self.candidate["app_state"]["bridge"]["route_config"]["route_id"] = VERIFY.TESTNET_PQ.bridge_route_id
        self.testnets = [VERIFY.load_json(TESTNET_V2)]

    def test_accepted_for_testnet_pq(self):
        result = VERIFY.validate(self.candidate, self.testnets, REHEARSAL_BOOTSTRAP, VERIFY.TESTNET_PQ)
        self.assertEqual(result["initial_validator_stake_atomic"], 4 * VERIFY.VALIDATOR_STAKE_ATOMIC)

    def test_refused_for_mainnet(self):
        with self.assertRaises(AssertionError) as raised:
            VERIFY.validate(self.candidate, self.testnets, REHEARSAL_BOOTSTRAP)
        self.assertIn("chain ID must be xitcoin", str(raised.exception))

    def mainnet_candidate(self, authority=VERIFY.MAINNET.authority):
        """The rehearsal genesis with the identity and amounts of the mainnet."""
        bootstrap = 41_000_000 * VERIFY.ATOMIC_PER_XTC
        text = json.dumps(self.candidate).replace(VERIFY.TESTNET_PQ.chain_id, "xitcoin")
        candidate = json.loads(text.replace(VERIFY.TESTNET_PQ.authority, authority))
        app = candidate["app_state"]
        coins = [{"denom": "axtc", "amount": str(bootstrap)}]
        app["bank"]["supply"] = coins
        app["bank"]["balances"] = [{"address": app["bank"]["balances"][0]["address"], "coins": coins}]
        app["bridge"] = bridge_genesis(outstanding_amount=str(bootstrap))
        app["gov"]["params"].update(VERIFY.COMMUNITY_VOTE_PARAMS)
        price = f"{VERIFY.MIN_GAS_PRICE_ATOMIC}.000000000000000000"
        app["feemarket"]["params"].update(min_gas_price=price, base_fee=price)
        candidate["consensus"]["params"]["block"] = {
            "max_bytes": str(VERIFY.BLOCK_MAX_BYTES), "max_gas": str(VERIFY.BLOCK_MAX_GAS)}
        for gentx in app["genutil"]["gen_txs"]:
            message = gentx["body"]["messages"][0]
            message["validator_address"] = VERIFY.MAINNET.operators[message["description"]["moniker"]]
        app["validator_admission"]["approved_validators"] = sorted(VERIFY.MAINNET.operators.values())
        return candidate, bootstrap

    def test_mainnet_against_every_testnet(self):
        testnets = [VERIFY.load_json(TESTNET_V2.parents[1] / chain_id / "genesis.json")
                    for chain_id in VERIFY.MAINNET.compared_testnets]
        candidate, bootstrap = self.mainnet_candidate()
        VERIFY.validate(candidate, testnets, bootstrap)
        # An identity of either testnet is refused, whichever comes first.
        for testnet in testnets:
            reused, _ = self.mainnet_candidate()
            message = testnet["app_state"]["genutil"]["gen_txs"][0]["body"]["messages"][0]
            reused["app_state"]["genutil"]["gen_txs"][0]["body"]["messages"][0]["validator_address"] = (
                message["validator_address"])
            with self.assertRaises(AssertionError) as raised:
                VERIFY.validate(reused, testnets, bootstrap)
            self.assertIn("testnet validator operator", str(raised.exception))
        reused, _ = self.mainnet_candidate(VERIFY.TESTNET_PQ.authority)
        with self.assertRaises(AssertionError):
            VERIFY.validate(reused, testnets, bootstrap)
        reused, _ = self.mainnet_candidate()
        reused["app_state"]["bridge"]["route_config"]["bridge_signers"][0] = TESTNET_PQ_ROLES[0]
        with self.assertRaises(AssertionError) as raised:
            VERIFY.validate(reused, testnets, bootstrap)
        self.assertIn("reviewed mainnet signers", str(raised.exception))
        # Two validators that swapped their operator addresses are refused.
        swapped, _ = self.mainnet_candidate()
        first, second = (gentx["body"]["messages"][0] for gentx in swapped["app_state"]["genutil"]["gen_txs"][:2])
        first["validator_address"], second["validator_address"] = second["validator_address"], first["validator_address"]
        with self.assertRaises(AssertionError) as raised:
            VERIFY.validate(swapped, testnets, bootstrap)
        self.assertIn("address of its moniker", str(raised.exception))

    def test_mainnet_fees_and_block_size(self):
        testnets = [VERIFY.load_json(TESTNET_V2.parents[1] / chain_id / "genesis.json")
                    for chain_id in VERIFY.MAINNET.compared_testnets]
        feemarket, block = ("app_state", "feemarket", "params"), ("consensus", "params", "block")
        for path, name, value, message in (
            (feemarket, "min_gas_price", "0.000000000000000000", "min_gas_price"),
            (feemarket, "base_fee", "1000000000.000000000000000000", "base_fee"),
            (feemarket, "no_base_fee", True, "from the first block"),
            (feemarket, "enable_height", "10", "from the first block"),
            (feemarket, "elasticity_multiplier", 0, "elasticity_multiplier"),
            (feemarket, "min_gas_multiplier", "0.000000000000000000", "min_gas_multiplier"),
            (block, "max_gas", "-1", "params.block"),
            (block, "max_bytes", "22020096", "params.block"),
            (("consensus", "params", "evidence"), "max_bytes", "22020096", "evidence.max_bytes"),
        ):
            candidate, bootstrap = self.mainnet_candidate()
            VERIFY.require(candidate, *path)[name] = value
            with self.assertRaises(AssertionError, msg=name) as raised:
                VERIFY.validate(candidate, testnets, bootstrap)
            self.assertIn(message, str(raised.exception), name)

    def test_changes_are_refused(self):
        cases = [
            (("app_state", "slashing", "params", "signed_blocks_window"), "100", "signed_blocks_window"),
            (("app_state", "validator_incentives", "authority"), VERIFY.TESTNET_ADMINISTRATIVE_MULTISIG, "testnet"),
            (("app_state", "validator_admission", "authority"), "xtc1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq9q7xmn",
             "authority must be"),
            (("consensus", "params", "validator", "pub_key_types"), ["ed25519"], "ml_dsa_65"),
            (("app_state", "bridge", "paused"), False, "must be paused"),
        ]
        for path, value, message in cases:
            candidate = json.loads(json.dumps(self.candidate))
            node = candidate
            for key in path[:-1]:
                node = node[key]
            node[path[-1]] = value
            with self.assertRaises(AssertionError, msg=path) as raised:
                VERIFY.validate(candidate, self.testnets, REHEARSAL_BOOTSTRAP, VERIFY.TESTNET_PQ)
            self.assertIn(message, str(raised.exception), path)

    def test_reused_testnet_bridge_identity_is_refused(self):
        bridge = self.candidate["app_state"]["bridge"]
        testnet = json.loads(json.dumps(self.testnets[0]))
        testnet["app_state"]["bridge"] = {"route_config": {"guardian": bridge["route_config"]["guardian"].upper()
                                                           .replace("0X", "0x")}}
        with self.assertRaises(AssertionError) as raised:
            VERIFY.validate(self.candidate, [*self.testnets, testnet], REHEARSAL_BOOTSTRAP, VERIFY.TESTNET_PQ)
        self.assertIn("testnet bridge signer", str(raised.exception))

    def test_min_self_delegation_equal_to_stake_is_refused(self):
        candidate = json.loads(json.dumps(self.candidate))
        message = candidate["app_state"]["genutil"]["gen_txs"][0]["body"]["messages"][0]
        message["min_self_delegation"] = str(VERIFY.VALIDATOR_STAKE_ATOMIC)
        with self.assertRaises(AssertionError) as raised:
            VERIFY.validate(candidate, self.testnets, REHEARSAL_BOOTSTRAP, VERIFY.TESTNET_PQ)
        self.assertIn("4,900,000 XTC", str(raised.exception))


if __name__ == "__main__":
    unittest.main()
