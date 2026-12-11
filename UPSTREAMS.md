# Upstream attribution

Xitcoin is built on open-source software from the Cosmos ecosystem.

The codebase includes and derives from components of:

- Cosmos SDK
- CometBFT
- IBC-Go
- Cosmos EVM
- evmOS and its predecessor work

Their licenses, notices and attribution requirements remain in force. Xitcoin does not claim authorship of upstream software.

Upstream project documentation and source repositories should be consulted for their respective maintenance and security policies.

The Cosmos SDK and go-ethereum forks used by the node, their upstream bases,
patches and licenses are described in [docs/forks.md](docs/forks.md).

## Versions

| Component | Version | Notes |
|---|---|---|
| Cosmos SDK | v0.55.2 | through the `xitcoin-xtc/cosmos-sdk` fork, see [docs/forks.md](docs/forks.md) |
| CometBFT | v0.40.1 | upstream, unmodified |
| IBC-Go | v11.2.1-rc.2 | upstream, unmodified; module path `github.com/lfdt-ibc/ibc-go/v11` since IBC-Go moved to LF Decentralized Trust. Release candidate: the first IBC-Go release built for Cosmos SDK v0.55. Move to v11.2.1 when it is tagged. |
| Cosmos EVM | a Cosmos SDK v0.54 development snapshot of upstream `main`, with the Cosmos SDK v0.55 port of upstream pull request [cosmos/evm#1362](https://github.com/cosmos/evm/pull/1362) applied here | the EVM code lives in this repository; upstream Cosmos EVM had no release on Cosmos SDK v0.55 when this port was made |
| go-ethereum | v1.17.2-cosmos-0 | through the `xitcoin-xtc/go-ethereum` fork, see [docs/forks.md](docs/forks.md) |
| Go | 1.26.12 | Cosmos SDK v0.55.2 requires 1.26.11; 1.26.12 fixes GO-2026-7037, 7039, 7049, 7051 and 7052 (net/http, mime/multipart) |
