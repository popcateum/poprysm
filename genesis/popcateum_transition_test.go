package genesis_test

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/genesis"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

func TestPopcateumEmptySlotForkTransitions(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg, err := params.PopcateumConfig()
	if err != nil {
		t.Fatal(err)
	}
	// Accelerate only the epochs on an isolated copy of the real genesis state.
	// The separate production schedule test pins the deployed epoch numbers.
	cfg.CapellaForkEpoch, cfg.DenebForkEpoch, cfg.ElectraForkEpoch, cfg.FuluForkEpoch = 3, 4, 5, 6
	cfg.InitializeForkSchedule()
	if err := params.SetActive(cfg); err != nil {
		t.Fatal(err)
	}
	st, err := genesis.State()
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{version.Altair, version.Bellatrix, version.Capella, version.Deneb, version.Electra, version.Fulu} {
		slot := primitives.Slot((i+1)*32 + 1)
		st, err = transition.ProcessSlots(context.Background(), st, slot)
		if err != nil || st.Version() != want || st.Slot() != slot {
			t.Fatalf("slot %d expected fork %d: %v", slot, want, err)
		}
		if st.Fork().CurrentVersion[3] != byte(i+1) {
			t.Fatalf("wrong fork domain at slot %d: %x", slot, st.Fork().CurrentVersion)
		}
	}
}
