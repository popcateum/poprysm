package params_test

import (
	"encoding/hex"
	"testing"

	"github.com/prysmaticlabs/prysm/v3/config/params"
)

func TestPopcateumMainnet(t *testing.T) {
	cfg, err := params.PopcateumConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigName != "popcateum-mainnet" || cfg.PresetBase != "mainnet" ||
		cfg.SecondsPerSlot != 6 || cfg.SlotsPerEpoch != 32 ||
		cfg.MinGenesisActiveValidatorCount != 64 || cfg.GenesisDelay != 86400 ||
		cfg.MaxEffectiveBalance != 32_000_000_000 || cfg.BaseRewardFactor != 6400 {
		t.Fatal("unexpected Popcateum genesis, timing or reward settings")
	}
	if cfg.DepositChainID != 1213 || cfg.DepositNetworkID != 1213 ||
		cfg.DepositContractAddress != "0x909ca70000000000000000000000000000000001" ||
		cfg.TerminalTotalDifficulty != "7288759620794051" {
		t.Fatal("unexpected Popcateum execution network or Merge settings")
	}
	if hex.EncodeToString(cfg.GenesisForkVersion) != "909ca700" ||
		hex.EncodeToString(cfg.AltairForkVersion) != "909ca701" || cfg.AltairForkEpoch != 1 ||
		hex.EncodeToString(cfg.BellatrixForkVersion) != "909ca702" || cfg.BellatrixForkEpoch != 2 ||
		cfg.CapellaForkEpoch != cfg.FarFutureEpoch {
		t.Fatal("unexpected Popcateum fork schedule")
	}
	undo, err := params.SetActiveWithUndo(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := undo(); err != nil {
			t.Fatal(err)
		}
	}()
	for version := range cfg.ForkVersionSchedule {
		got, err := params.ByVersion(version)
		if err != nil || got != cfg {
			t.Fatalf("fork version %x resolved to the wrong config: %v", version, err)
		}
	}
	if params.MainnetConfig().SecondsPerSlot != 12 {
		t.Fatal("upstream Ethereum mainnet profile changed")
	}
}
