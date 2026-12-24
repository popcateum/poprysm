# Poprysm

Poprysm runs the Popcateum consensus layer, branded **Popcorn**. Its two commands are `poprysm beacon` and `poprysm validator`. This version is based on Prysm v7.5.0-rc.2 and includes the Popcateum mainnet schedule through Popsicle and Glamsterdam.

## Build

Use Go 1.26.10 and a C compiler. From the repository root, run

```sh
mkdir -p build/bin
CGO_ENABLED=1 go build -trimpath -o ./build/bin/poprysm ./cmd/poprysm
./build/bin/poprysm --version
```

The upstream Docker cross-build accepts `make dist poprysm` on its supported build host.

### Release builds

Run **Poprysm release binaries** from `main` with an existing release tag. The workflow builds Linux (amd64 and arm64) and Windows (amd64) from that tag. It stores artifacts for seven days and does not publish a release.

Build both macOS archives locally on a Mac with Xcode Command Line Tools. For example, to rebuild v7.3.7, run

```sh
git fetch origin tag v7.3.7
./hack/build-poprysm-release.sh v7.3.7 arm64
./hack/build-poprysm-release.sh v7.3.7 amd64
```

The script builds a temporary checkout and writes the archives to `dist/`. It runs tests and CLI checks on the native architecture. For a cross-build it verifies the Mach-O architecture. Test the resulting executable on the target architecture before publishing.

## Run on Popcateum mainnet

Upgrade Gpop, Poprysm beacon, validator and any external signer or explicit fork schedule before epoch 11,000 (slot 352,000, December 23, 2026 at 19:32:18 UTC). Gpop must install the system contracts at the same epoch. Gloas and Amsterdam start at epoch 11,010 (slot 352,320, December 23 at 20:04:18 UTC). Retain the existing data directories, JWT, validator wallet and slashing-protection history. For an external-disk installation on macOS, run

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

Starting with epoch 4,500, each epoch adds a deposit budget of `floor(total active effective POP / 512)` whole POP, with a floor of 2,048 POP and a ceiling of 8,192 POP. Up to 100 pending deposit entries are processed in queue order per epoch. Finality checks and previously accumulated deposit credit carry across the fork. The first new budget is applied when slot 144,031 transitions to 144,032. Validator activation still requires 32 POP, compounding validators retain a 2,048 POP maximum effective balance, and exits and consolidations retain their own limits.

| Setting | Popcateum mainnet |
| --- | --- |
| Slot / epoch | 6 seconds / 32 slots (192 seconds) |
| Existing genesis | Unix time 1795942338, validators root `0x4ac30c0a8a8e768aa9c1d22ce6cc750dccc5dd7e36d6914c98a72e2b6a93c6d8` |
| Genesis / Altair / Bellatrix | `0x909ca700` / `0x909ca701` at epoch 1 / `0x909ca702` at epoch 2 |
| Capella / Deneb / Electra / Fulu | Epochs 1500 / 1510 / 1520 / 1530, fork versions `0x909ca703` through `0x909ca706` |
| Popping | Epoch 4500, fork version `0x909ca709`, Fulu beacon API and SSZ schema |
| Popsicle | Epoch 11000, fork version `0x909ca70a`, Fulu beacon API and SSZ schema |
| Glamsterdam | Gloas at epoch 11010, fork version `0x909ca70b`, Amsterdam at Unix time 1798056258 |
| Default validator gas target | 200,000,000 from epoch 11010. Explicit proposer preferences take precedence. |
| Gloas gossip | `MIN_TRANSACTION_GAS=4096` bounds the transaction count in a payload. Wallet gas estimates and transaction fees are unchanged. |
| Heze | Reserved version `0x909ca70c`, no activation epoch |
| Reward factor | 6,400 before Popsicle. [Stake-dependent after activation](tools/popsicle/README.md) |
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
  jq '.data | {CONFIG_NAME, SECONDS_PER_SLOT, SLOTS_PER_EPOCH, GENESIS_FORK_VERSION, POPSICLE_FORK_VERSION, POPSICLE_FORK_EPOCH, GLOAS_FORK_VERSION, GLOAS_FORK_EPOCH, BASE_REWARD_FACTOR}'
```

## License

[GNU General Public License v3.0](LICENSE.md) · [Terms of Use](TERMS_OF_SERVICE.md)
