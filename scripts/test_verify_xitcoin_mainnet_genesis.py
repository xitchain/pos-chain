"""Tests for the gentx signature and post-quantum checks of verify-xitcoin-mainnet-genesis.py.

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


if __name__ == "__main__":
    unittest.main()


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
