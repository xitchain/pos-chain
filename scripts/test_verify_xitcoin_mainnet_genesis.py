"""Tests for the gentx signature, post-quantum and bridge checks of verify-xitcoin-mainnet-genesis.py.

Run with `python3 -m unittest scripts/test_verify_xitcoin_mainnet_genesis.py`
or `make test-scripts`.
"""

import base64
import importlib.util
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
                "fee_collector": "xtc1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq9q7xmn"}


def bridge_genesis(**extra):
    bridge = {
        "paused": True, "outstanding_amount": "1000",
        "route_config": {"enabled": False, "source_chain_id": "25", "max_outstanding_amount": "1000"},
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

    def test_commission(self):
        VERIFY.validate_bridge(bridge_genesis(), 1000)
        self.rejected(bridge_genesis(fee_params=None), "fee_params is required")
        self.rejected(bridge_genesis(fee_params={**MAINNET_FEES, "extra": 1}), "fee_params is required")
        for bps in (0, 9, 11, 100, "10"):
            self.rejected(bridge_genesis(fee_params={**MAINNET_FEES, "fee_bps": bps}), "fee_bps must be 10")
        for minimum in (None, "0", "1", 10**18, "01000000000000000000"):
            self.rejected(bridge_genesis(fee_params={**MAINNET_FEES, "min_outbound_fee": minimum}), "1 XTC")
        for collector in (None, "", "cosmos1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqnrql8a", "0x" + "fe" * 20,
                          VERIFY.TESTNET_ADMINISTRATIVE_MULTISIG, "xtc1short"):
            self.rejected(bridge_genesis(fee_params={**MAINNET_FEES, "fee_collector": collector}), "fee_collector")

    def test_nothing_pre_consumed(self):
        self.rejected(bridge_genesis(outbound_daily_usage={"utc_day": 1, "amount": "1"}), "daily usage")
        self.rejected(bridge_genesis(processed_guardian_pauses=["0x" + "ab" * 32]), "guardian pauses")
        self.rejected(bridge_genesis(outbound_fee_escrows=[
            {"request_id": "0x" + "ab" * 32, "fee": "1", "matures_unix": 1}]), "held outbound commissions")
        VERIFY.validate_bridge(bridge_genesis(outbound_fee_escrows=[]), 1000)


if __name__ == "__main__":
    unittest.main()
