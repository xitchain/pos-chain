// SPDX-License-Identifier: LGPL-3.0-only
pragma solidity >=0.8.18;

/// @dev Address of the ML-DSA-65 signature verification precompile.
address constant MLDSA65_PRECOMPILE_ADDRESS = 0x0000000000000000000000000000000000000900;

/// @dev ML-DSA-65 (NIST FIPS 204) sizes, in bytes.
uint256 constant MLDSA65_PUBLIC_KEY_SIZE = 1952;
uint256 constant MLDSA65_SIGNATURE_SIZE = 3309;

/// @title MLDSA65
/// @notice Verifies ML-DSA-65 signatures through the Xitcoin precompile at
/// 0x…0900. The precompile verifies "pure" ML-DSA-65 with an empty context,
/// the same scheme as Cosmos `ml_dsa_65` keys. It costs 13 500 gas plus 8 gas
/// per 32-byte word of the message.
/// @dev This only lets a contract check a signature. Ethereum transactions are
/// still sent and paid for by secp256k1 (ECDSA) accounts.
library MLDSA65 {
    /// @notice Returns true if `signature` is a valid ML-DSA-65 signature of
    /// `message` by `publicKey`. Returns false for any malformed input.
    function verify(
        bytes memory publicKey,
        bytes memory message,
        bytes memory signature
    ) internal view returns (bool) {
        if (publicKey.length != MLDSA65_PUBLIC_KEY_SIZE || signature.length != MLDSA65_SIGNATURE_SIZE) {
            return false;
        }
        (bool ok, bytes memory ret) = MLDSA65_PRECOMPILE_ADDRESS.staticcall(
            abi.encodePacked(publicKey, signature, message)
        );
        return ok && ret.length == 32 && abi.decode(ret, (uint256)) == 1;
    }
}
