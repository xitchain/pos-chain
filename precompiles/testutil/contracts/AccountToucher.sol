// SPDX-License-Identifier: MIT
pragma solidity ^0.8.0;

/// @dev TouchedChild is created by AccountToucher with CREATE2.
contract TouchedChild {
    receive() external payable {}

    function ping() external pure returns (uint256) {
        return 1;
    }
}

/// @dev AccountToucher touches accounts without giving them anything, so
/// that the EIP-161 handling of the StateDB can be checked: every EVM call
/// touches its target (a STATICCALL adds a zero balance to it), and an
/// account that did not exist and stays empty must not be written.
contract AccountToucher {
    constructor() payable {}

    receive() external payable {}

    /// @dev STATICCALLs every target with empty calldata.
    function touch(address[] calldata targets) public view {
        for (uint256 i = 0; i < targets.length; i++) {
            (bool ok, ) = targets[i].staticcall("");
            ok;
        }
    }

    /// @dev Touches every target, then sends `value` wei to `recipient`.
    function touchAndSend(address[] calldata targets, address payable recipient, uint256 value) external {
        touch(targets);
        (bool ok, ) = recipient.call{value: value}("");
        require(ok, "transfer failed");
    }

    /// @dev Address of the TouchedChild that `deploy(salt)` creates.
    function predict(bytes32 salt) external view returns (address) {
        bytes32 hash = keccak256(
            abi.encodePacked(bytes1(0xff), address(this), salt, keccak256(type(TouchedChild).creationCode))
        );
        return address(uint160(uint256(hash)));
    }

    /// @dev Creates a TouchedChild with CREATE2.
    function deploy(bytes32 salt) external returns (address) {
        return address(new TouchedChild{salt: salt}());
    }
}
