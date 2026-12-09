// SPDX-License-Identifier: LGPL-3.0-only
pragma solidity >=0.8.18;

import "../../mldsa65/MLDSA65.sol";

/// @title MLDSA65Wallet
/// @notice Minimal example of a smart-contract wallet controlled by an
/// ML-DSA-65 key. Anyone may relay a call, but the wallet executes it only if
/// it carries a valid ML-DSA-65 signature of its owner.
/// @dev Example only, not audited. The relayer that submits `execute` is an
/// ordinary secp256k1 account and pays the gas; the wallet's funds are
/// protected by the ML-DSA-65 key alone. The wallet stores the keccak256 hash
/// of the 1952-byte public key, which is passed with each call.
contract MLDSA65Wallet {
    bytes32 public immutable publicKeyHash;
    uint256 public nonce;

    event Executed(uint256 indexed nonce, address indexed to, uint256 value, bytes data);

    error InvalidPublicKey();
    error InvalidSignature();
    error CallFailed(bytes returnData);

    constructor(bytes memory publicKey) {
        if (publicKey.length != MLDSA65_PUBLIC_KEY_SIZE) revert InvalidPublicKey();
        publicKeyHash = keccak256(publicKey);
    }

    receive() external payable {}

    /// @notice The bytes the owner signs with ML-DSA-65 (empty context) to
    /// authorize a call. They bind the chain, this wallet and the nonce, so a
    /// signature cannot be replayed.
    function message(address to, uint256 value, bytes calldata data, uint256 callNonce)
        public
        view
        returns (bytes memory)
    {
        return abi.encode(block.chainid, address(this), callNonce, to, value, keccak256(data));
    }

    /// @notice Executes a call signed by the owner's ML-DSA-65 key.
    function execute(
        address to,
        uint256 value,
        bytes calldata data,
        bytes calldata publicKey,
        bytes calldata signature
    ) external returns (bytes memory) {
        if (keccak256(publicKey) != publicKeyHash) revert InvalidPublicKey();
        uint256 callNonce = nonce;
        if (!MLDSA65.verify(publicKey, message(to, value, data, callNonce), signature)) {
            revert InvalidSignature();
        }
        nonce = callNonce + 1;

        (bool ok, bytes memory ret) = to.call{value: value}(data);
        if (!ok) revert CallFailed(ret);
        emit Executed(callNonce, to, value, data);
        return ret;
    }
}
