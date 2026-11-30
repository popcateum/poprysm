// Command poprysm runs the Popcateum beacon node or validator.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/OffchainLabs/prysm/v7/cmd"
	beacon "github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/app"
	bflags "github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	validator "github.com/OffchainLabs/prysm/v7/cmd/validator/app"
	vflags "github.com/OffchainLabs/prysm/v7/cmd/validator/flags"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/urfave/cli/v2"
)

const usage = `Poprysm — Popcateum consensus client

Usage:
  poprysm beacon [flags]             Run a Popcateum mainnet beacon node
  poprysm validator [flags]          Run a Popcateum mainnet validator
  poprysm validator accounts import  Import validator keystores
  poprysm --version                  Show client version

Use --help after either role for its flags and commands.`

func main() {
	version.UsePoprysm()
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		fmt.Println(usage)
		return nil
	}
	role := args[0]
	switch role {
	case "help", "--help", "-h":
		fmt.Println(usage)
		return nil
	case "version", "--version", "-v":
		fmt.Println(version.Poprysm())
		return nil
	case "beacon", "validator":
	default:
		return fmt.Errorf("unknown command %q\n%s", role, usage)
	}
	root, err := dataRoot()
	if err != nil {
		return err
	}
	features.Mainnet.Usage = "Use the built-in Popcateum mainnet configuration (default)."
	for _, f := range []*cli.BoolFlag{features.HoodiTestnet, features.HoleskyTestnet, features.SepoliaTestnet} {
		f.Hidden = true
	}
	cmd.DataDirFlag.Value = filepath.Join(root, role)
	cmd.RestoreTargetDirFlag.Value = cmd.DataDirFlag.Value
	argv := append([]string{"poprysm " + role}, args[1:]...)
	if role == "validator" {
		vflags.WalletDirFlag.Value = filepath.Join(root, "wallet")
		vflags.BackupDirFlag.Value = root
		vflags.BeaconRPCProviderFlag.Value = "127.0.0.1:34000"
		vflags.BeaconRESTApiProviderFlag.Value = "http://127.0.0.1:33500"
		vflags.MonitoringPortFlag.Value = 35051
		return validator.Run(argv, true)
	}
	cfg, err := params.PopcateumConfig()
	if err != nil {
		return err
	}
	network := params.BeaconNetworkConfig().Copy()
	network.ContractDeploymentBlock = 8905000
	network.BootstrapNodes = []string{params.PopcateumBeaconTree}
	params.OverrideBeaconNetworkConfig(network)
	cmd.BootstrapNode.Value = cli.NewStringSlice(network.BootstrapNodes...)
	cmd.P2PUDPPort.Value = 32000
	cmd.P2PTCPPort.Value = 33000
	cmd.P2PQUICPort.Value = 33000
	cmd.P2PMaxPeers.Value = 100
	bflags.ExecutionEngineEndpoint.Value = "http://127.0.0.1:9551"
	bflags.DepositContractFlag.Value = cfg.DepositContractAddress
	bflags.ContractDeploymentBlock.Value = int(network.ContractDeploymentBlock)
	bflags.RPCPort.Value = 34000
	bflags.HTTPServerPort.Value = 33500
	bflags.MonitoringPortFlag.Value = 35050
	bflags.MinSyncPeers.Value = 1
	bflags.MinPeersPerSubnet.Value = 0
	return beacon.Run(argv, true)
}

func dataRoot() (string, error) {
	if runtime.GOOS == "windows" {
		local, err := os.UserCacheDir() // %LocalAppData%
		if err != nil {
			return "", err
		}
		return filepath.Join(local, "Poprysm", "mainnet"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Poprysm", "mainnet"), nil
	}
	return filepath.Join(home, ".poprysm", "mainnet"), nil
}
