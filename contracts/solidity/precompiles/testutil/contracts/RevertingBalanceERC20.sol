// SPDX-License-Identifier: MIT
pragma solidity ^0.8.0;

/// @dev RevertingBalanceERC20 is a non-standard token whose balanceOf
/// reverts. x/erc20 queries balanceOf through CallEVM when it converts a
/// native ERC-20 token, also from the ICS-20 precompile: the failed query
/// must cost the precompile call only the gas it used.
contract RevertingBalanceERC20 {
    string public constant name = "Reverting Balance";
    string public constant symbol = "RVB";
    uint8 public constant decimals = 18;
    uint256 public constant totalSupply = 1e30;

    function balanceOf(address) external pure returns (uint256) {
        revert("balanceOf reverts");
    }

    function allowance(address, address) external pure returns (uint256) {
        return 0;
    }

    function approve(address, uint256) external pure returns (bool) {
        return true;
    }

    function transfer(address, uint256) external pure returns (bool) {
        return true;
    }

    function transferFrom(address, address, uint256) external pure returns (bool) {
        return true;
    }
}
