package genesis

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

func TestPopcateumProductionGenesisAndSchedule(t *testing.T) {
	cfg, err := params.PopcateumConfig()
	if err != nil {
		t.Fatal(err)
	}
	params.SetupTestConfigCleanup(t)
	if err = params.SetActive(cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.SlotDurationMillis() != 6000 || cfg.SlotsPerEpoch != 32 || cfg.BaseRewardFactor != 6400 || cfg.DepositChainID != 1213 || len(cfg.BlobSchedule) != 0 {
		t.Fatal("Popcateum configuration changed")
	}
	if cfg.MinGenesisActiveValidatorCount != 64 || cfg.GenesisDelay != 86400 ||
		cfg.DepositNetworkID != 1213 || cfg.DepositContractAddress != "0x909ca70000000000000000000000000000000001" ||
		cfg.TerminalTotalDifficulty != "7288759620794051" {
		t.Fatal("unexpected Popcateum genesis or execution-network settings")
	}
	for epoch, want := range map[primitives.Epoch]int{1510: 6, 1520: 9, 1530: 9, 2000: 9, 4500: 9} {
		if got := cfg.MaxBlobsPerBlockAtEpoch(epoch); got != want {
			t.Fatalf("epoch %d allows %d blobs, want %d", epoch, got, want)
		}
	}
	if cfg.MaxEffectiveBalanceElectra != 2048_000_000_000 || cfg.MinActivationBalance != 32_000_000_000 {
		t.Fatal("unexpected Electra compounding or activation balance")
	}
	epochs := []primitives.Epoch{0, 1, 2, 1500, 1510, 1520, 1530}
	for i, e := range epochs {
		v := [4]byte{0x90, 0x9c, 0xa7, byte(i)}
		if got, ok := cfg.ForkVersionSchedule[v]; !ok || got != e {
			t.Fatalf("fork %x epoch %d, want %d", v, got, e)
		}
	}
	popping := [4]byte{0x90, 0x9c, 0xa7, 0x09}
	if cfg.ForkVersionSchedule[popping] != 4500 || cfg.ForkVersionNames[popping] != "popping" || params.GetNetworkScheduleEntry(4499).ForkVersion != [4]byte(cfg.FuluForkVersion) || params.GetNetworkScheduleEntry(4500).ForkVersion != popping {
		t.Fatal("incorrect Popping mainnet schedule")
	}
	for _, epoch := range []primitives.Epoch{4499, 4500} {
		digest := params.ForkDigest(epoch)
		fork, _, err := params.ForkDataFromDigest(digest)
		if err != nil || fork != params.GetNetworkScheduleEntry(epoch).ForkVersion || params.ForkDigest(4499) == params.ForkDigest(4500) {
			t.Fatalf("incorrect gossip digest at epoch %d: %x, %v", epoch, digest, err)
		}
	}
	st, err := embeddedGenesisData[params.PopcateumName].embeddedState()
	if err != nil {
		t.Fatal(err)
	}
	root, err := st.HashTreeRoot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", root) != "1a01f9abc8e11a0b36a7065765180579763a540f2c4d5aeaeaa3b8f2c7f7d86b" || st.GenesisTime().Unix() != params.PopcateumGenesisTime || [32]byte(st.GenesisValidatorsRoot()) != cfg.GenesisValidatorsRoot {
		t.Fatalf("unexpected production genesis root %x timestamp %v", root, st.GenesisTime())
	}
	b, err := embeddedGenesisData[params.PopcateumName].embeddedBytes()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("verified genesis SSZ (snappy) sha256 %x", sha256.Sum256(b))
}
