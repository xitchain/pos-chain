# Community votes

Anyone can ask a question to the network on chain, and everyone who stakes XTC
votes on it. The result is public and recorded in the blocks.

A vote **executes nothing**. The chain refuses every proposal that carries a
message, so a vote cannot move funds, change a parameter, add a validator or
install a release, even if it passes. The accounts in charge of those actions
(`docs/testnet-pq.md`) apply the result with their own signatures.

Status: in the code, not yet installed on any network. It starts with the
coordinated upgrade `xitcoin-community-votes-v1` on the testnet, and from
genesis on mainnet.

## Rules

| | Testnet | Mainnet |
| --- | ---: | ---: |
| Deposit, paid with the proposal | 5 XTC | 1,000 XTC |
| Voting period | 2 days | 7 days |
| Deposit of an expedited vote | 25 XTC | 5,000 XTC |
| Expedited voting period | 1 day | 3 days |

- One staked XTC is one vote. Liquid XTC does not vote.
- A delegator who does not vote follows the validator. A delegator who votes
  decides for their own stake.
- A vote can be changed until the end of the period. Choices: yes, no, abstain,
  no with veto.
- A proposal passes when at least 33.4 % of the staked XTC voted and more than
  half of the votes other than abstain are yes (two thirds for an expedited
  vote). It is rejected when 33.4 % of the votes are vetoes.
- The deposit is returned at the end, whatever the result, except after a veto.
  The deposit of a vetoed proposal, and half of the deposit of a proposal
  cancelled by its author, go to the validator incentive treasury. Nothing is
  destroyed.

## Commands

```bash
cat > vote.json <<'JSON'
{"title": "Question", "summary": "What is proposed and why.", "metadata": "community vote", "deposit": "5000000000000000000axtc"}
JSON
xitcoind tx gov submit-proposal vote.json --from <account>
xitcoind tx gov vote <proposal id> yes --from <account>
xitcoind query gov tally <proposal id>
```

The explorer lists the votes under **Governance** and has the vote button.

## Code

- `x/validatoradmission/ante.go` and `gov_hooks.go` refuse messages, whatever
  the path to `x/gov`; the EVM governance precompile accepts no proposal.
- `evmd/community_votes.go` holds the terms, the upgrade and the destination of
  forfeited deposits.
- `scripts/verify-xitcoin-mainnet-genesis.py` checks the mainnet terms.
