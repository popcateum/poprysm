# Poprysm

Poprysm runs the Popcateum consensus layer, branded **Popcorn**. Its two commands are `poprysm beacon` and `poprysm validator`. The fork starts from [Prysm v3.1.2](https://github.com/OffchainLabs/prysm/tree/v3.1.2) and supports the deposit-driven genesis and Bellatrix Merge with [Maine Coon gpop](https://github.com/popcateum/go-popcateum). Capella and later upgrades require a subsequent client release.

## Build

Use a C compiler and Go 1.19.13 for this upstream dependency set. With a recent Go launcher on macOS:

```sh
CGO_ENABLED=1 CGO_CFLAGS='-O2 -g -gdwarf-4' GOTOOLCHAIN=go1.19.13 \
  go build -trimpath -o ./bin/poprysm ./cmd/poprysm
./bin/poprysm --version
```

On Linux, use the same build command without `CGO_CFLAGS`. With Go 1.19.13 installed directly, `GOTOOLCHAIN` can be omitted. The executable contains both roles.

## Run on Popcateum mainnet

Start a synced Maine Coon execution client with its authenticated Engine API on `127.0.0.1:9551`. Point the beacon process at that client's JWT file. The first node follows the deposits from Popstar to derive genesis.

```sh
./bin/poprysm beacon --jwt-secret /path/to/gpop/jwtsecret
```

On the machine that will sign, import the EIP-2335 validator keystores once. Start the validator in a second terminal, supplying the execution address for proposal fees.

```sh
./bin/poprysm validator accounts import --keys-dir /path/to/validator_keys
./bin/poprysm validator --suggested-fee-recipient "$FEE_RECIPIENT"
```

When moving an existing Popcateum validator, stop its old signer first. Use its existing wallet and slashing-protection database with `--wallet-dir` and `--datadir`, or migrate its slashing history before signing. The 6-second setting applies from mainnet genesis. A chain already started at 12 seconds needs its own coordinated transition.

### Defaults

| Setting | Popcateum mainnet |
| --- | --- |
| Slot / epoch | 6 seconds / 32 slots (192 seconds) |
| Genesis | 64 validators with 32 POP each, 86,400-second genesis delay |
| Genesis / Altair / Bellatrix | `0x909ca700` / `0x909ca701` at epoch 1 / `0x909ca702` at epoch 2 |
| Reward factor | 6,400 |
| Execution chain and network ID | 1213 |
| Deposit contract / first block scanned | `0x909ca70000000000000000000000000000000001` / 8,905,000 |
| Terminal total difficulty | 7,288,759,620,794,051 |
| Discovery / peer connections | UDP 32000 / TCP 33000 |
| Peer target / inbound target | 100 total / 80 inbound |
| Beacon REST / gRPC | 127.0.0.1:33500 / 127.0.0.1:34000 |
| Beacon / validator metrics | 127.0.0.1:35050 / 127.0.0.1:35051 |

The [chain configuration](config/params/popcateum.yaml) is embedded in the executable. At startup the beacon node reads the signed consensus ENR tree at `beacon.popdisco.popcateum.org`. The tree signing public key and an emergency beacon ENR are built into Poprysm. A successful lookup supplies the current public peers, including verified community nodes. A DNS outage falls back to the bundled ENR. Use `--bootstrap-node /path/to/bootstrap_nodes.yaml` to override automatic discovery with your own list of beacon ENRs. Each beacon still needs a connected execution client.

On a home router that supports UPnP, add `--enable-upnp` to the beacon command to request mappings for both P2P ports. Poprysm renews the mappings, signs the external IP and assigned ports into its ENR, and advertises changes to discovery peers. It also supports NAT-PMP. If your router cannot accept inbound internet traffic (for example, behind carrier-grade NAT), the beacon can still dial public peers. Use `--p2p-max-peers` to override the peer target. A node admits up to five concurrent peer identities from the same non-loopback IP. Disconnecting frees a slot for another peer.

The default data root is `~/Library/Application Support/Poprysm/mainnet` on macOS, `~/.poprysm/mainnet` on Linux and `%LOCALAPPDATA%\Poprysm\mainnet` on Windows. The beacon database, validator database and wallet use separate subdirectories named `beacon`, `validator` and `wallet`. Both roles accept Prysm's `--config-file` for runtime flags and `--chain-config-file` for an explicit chain specification. Pass the same consensus settings to all participants.

Check the running node before signing:

```sh
curl -fsS http://127.0.0.1:33500/eth/v1/config/spec | \
  jq '.data | {CONFIG_NAME, SECONDS_PER_SLOT, SLOTS_PER_EPOCH, GENESIS_FORK_VERSION, BASE_REWARD_FACTOR}'
```

## License

[GNU General Public License v3.0](LICENSE.md) · [Terms of Use](TERMS_OF_SERVICE.md)
