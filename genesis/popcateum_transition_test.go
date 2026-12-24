package genesis_test

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz/detect"
	"github.com/OffchainLabs/prysm/v7/genesis"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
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
	cfg.PoppingForkEpoch, cfg.PopsicleForkEpoch, cfg.GloasForkEpoch = 7, 8, 9
	cfg.InitializeForkSchedule()
	if err := params.SetActive(cfg); err != nil {
		t.Fatal(err)
	}
	genesis.StoreEmbeddedDuringTest(t, params.PopcateumName)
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
	key := st.PubkeyAtIndex(0)
	queue := make([]*ethpb.PendingDeposit, 140)
	for i := range queue {
		queue[i] = &ethpb.PendingDeposit{PublicKey: key[:], WithdrawalCredentials: make([]byte, 32), Signature: make([]byte, 96), Amount: 32_000_000_000}
	}
	if err := st.SetPendingDeposits(queue); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		epoch             primitives.Epoch
		schema, remaining int
		previous, current []byte
	}{
		{7, version.Fulu, 136, cfg.FuluForkVersion, cfg.PoppingForkVersion},
		{8, version.Fulu, 72, cfg.PoppingForkVersion, cfg.PopsicleForkVersion},
		{9, version.Gloas, 8, cfg.PopsicleForkVersion, cfg.GloasForkVersion},
		{10, version.Gloas, 0, cfg.PopsicleForkVersion, cfg.GloasForkVersion},
	} {
		st, err = transition.ProcessSlots(t.Context(), st, primitives.Slot(tc.epoch)*cfg.SlotsPerEpoch)
		if err != nil {
			t.Fatal(err)
		}
		fork := st.Fork()
		left, err := st.PendingDeposits()
		if err != nil || len(left) != tc.remaining || st.Version() != tc.schema || !bytes.Equal(fork.CurrentVersion, tc.current) || !bytes.Equal(fork.PreviousVersion, tc.previous) {
			t.Fatalf("epoch %d: schema %d, fork %x -> %x, queue %d: %v", tc.epoch, st.Version(), fork.PreviousVersion, fork.CurrentVersion, len(left), err)
		}
		if tc.epoch <= cfg.GloasForkEpoch {
			digest := params.ForkDigest(tc.epoch)
			v, e, err := params.ForkDataFromDigest(digest)
			if err != nil || e != tc.epoch || v != [4]byte(tc.current) || digest == params.ForkDigest(tc.epoch-1) {
				t.Fatalf("epoch %d fork digest %x: version %x epoch %d: %v", tc.epoch, digest, v, e, err)
			}
			wire, err := st.MarshalSSZ()
			if err != nil {
				t.Fatal(err)
			}
			original, err := st.HashTreeRoot(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			// Pin the accelerated mainnet fixture to Poprysm v7.3.6 across the upstream rebase.
			expected := map[primitives.Epoch]string{
				7: "b9fea001d06ef46d604d8d6b91ddc39d36fa60f9964fbe176ca7ae30ba2a1cff",
				8: "95aa3b15f82752e23f5bf41c6c2c8497069034f1d8b2de6a4f7f0ffb4b51bfcb",
				9: "2a4b551a8da0672ccbf8d17395ee3f02cc11941ab33931cff495def2c4518793",
			}
			if fmt.Sprintf("%x", original) != expected[tc.epoch] {
				t.Fatalf("epoch %d diverged from Poprysm v7.3.6: %x", tc.epoch, original)
			}
			st, err = detect.UnmarshalState(wire)
			if err != nil {
				t.Fatal(err)
			}
			restored, err := st.HashTreeRoot(t.Context())
			if err != nil || original != restored {
				t.Fatalf("epoch %d checkpoint SSZ changed state root: %x / %x: %v", tc.epoch, original, restored, err)
			}
		}
	}
}
