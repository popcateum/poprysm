# Poprysm

Poprysm runs the Popcateum consensus layer, branded **Popcorn**. Its two commands are `poprysm beacon` and `poprysm validator`. This version is based on Prysm v7.3.2. It embeds the public state of the existing Popcateum beacon genesis and activates Capella, Deneb, Electra and Fulu on mainnet.

## Build

Use Go 1.26.10 and a C compiler. From the repository root, run

```sh
mkdir -p build/bin
CGO_ENABLED=1 go build -trimpath -o ./build/bin/poprysm ./cmd/poprysm
./build/bin/poprysm --version
```

The upstream Docker cross-build accepts `make dist poprysm` on its supported build host.

## Run on Popcateum mainnet

Upgrade the execution and consensus clients after the Merge has finalized and before epoch 1500. Retain a consistent backup of the beacon DB, validator wallet and slashing-protection DB before opening them with the new clients. Preserve the node's existing data directories and JWT. For an external-disk installation on macOS, run

```sh
./build/bin/poprysm beacon --datadir "/Volumes/disk_1/chain/Popcateum/beacon" \
  --execution-endpoint http://127.0.0.1:9551 \
  --jwt-secret "/Volumes/disk_1/chain/Popcateum/gpop/jwtsecret"
```

On the machine that will sign, import the EIP-2335 validator keystores once. Start the validator in a second terminal, supplying the execution address for proposal fees.

```sh
./build/bin/poprysm validator accounts import --keys-dir /path/to/validator_keys
./build/bin/poprysm validator --suggested-fee-recipient "$FEE_RECIPIENT"
```

For an existing signer, point `--datadir` and `--wallet-dir` at the original directories. The REST provider defaults to `http://127.0.0.1:33500`. When moving a Popcateum validator, stop its old signer first. Use its existing wallet and slashing-protection database with `--wallet-dir` and `--datadir`, or migrate its slashing history before signing. The 6-second setting applies from mainnet genesis. A chain already started at 12 seconds needs its own coordinated transition.

### Defaults

| Setting | Popcateum mainnet |
| --- | --- |
| Slot / epoch | 6 seconds / 32 slots (192 seconds) |
| Existing genesis | Unix time 1795942338, validators root `0x4ac30c0a8a8e768aa9c1d22ce6cc750dccc5dd7e36d6914c98a72e2b6a93c6d8` |
| Genesis / Altair / Bellatrix | `0x909ca700` / `0x909ca701` at epoch 1 / `0x909ca702` at epoch 2 |
| Capella / Deneb / Electra / Fulu | Epochs 1500 / 1510 / 1520 / 1530, fork versions `0x909ca703` through `0x909ca706` |
| Reward factor | 6,400 |
| Execution chain and network ID | 1213 |
| Deposit contract / first block scanned | `0x909ca70000000000000000000000000000000001` / 8,905,000 |
| Terminal total difficulty | 7,288,759,620,794,051 |
| Discovery / peer connections | UDP 32000 / TCP 33000 / QUIC UDP 33000 |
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
