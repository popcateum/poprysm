package altair

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/epoch/precompute"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestPopsicleThresholds(t *testing.T) {
	cfg, err := params.PopcateumConfig()
	require.NoError(t, err)
	const epoch = 11000
	const pop = 1_000_000_000
	require.Equal(t, uint64(6400), rewardFactor(cfg, epoch-1, 500_000_000*pop))
	require.Equal(t, 6207, len(popsicleThresholds))
	for i, threshold := range popsicleThresholds {
		if i > 0 && threshold <= popsicleThresholds[i-1] {
			t.Fatalf("threshold %d is not increasing", i)
		}
		high := uint64(6400 - i)
		gwei := uint64(threshold) * pop
		require.Equal(t, high-1, rewardFactor(cfg, epoch, gwei))
		require.Equal(t, high, rewardFactor(cfg, epoch, gwei-1))
		require.Equal(t, uint64(6400), rewardFactor(cfg, epoch-1, gwei))
	}
	require.Equal(t, uint64(193), rewardFactor(cfg, epoch, ^uint64(0)))
	require.Equal(t, uint64(64), rewardFactor(params.MainnetConfig(), epoch, 500_000_000*pop))
}

func TestPopsicleRewards(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg, err := params.PopcateumConfig()
	require.NoError(t, err)
	require.NoError(t, params.SetActive(cfg))
	const pop = 1_000_000_000
	for _, tt := range []struct{ stake, factor, perInc uint64 }{
		{40_000_000, 6400, 32000}, {48_163_003, 6400, 29162}, {48_163_004, 6399, 29157},
		{100_000_000, 6225, 19685}, {200_000_000, 4159, 9299}, {300_000_000, 1491, 2722},
		{400_000_000, 391, 618}, {499_999_999, 194, 274}, {500_000_000, 193, 272},
		{1_000_000_000, 193, 193}, {300_000_000, 1491, 2722}, {40_000_000, 6400, 32000},
	} {
		for _, epoch := range []primitives.Epoch{11000, 11009, 11010, 11011} {
			require.Equal(t, tt.factor, rewardFactor(cfg, epoch, tt.stake*pop))
			got, err := BaseRewardPerIncrement(epoch, tt.stake*pop)
			require.NoError(t, err)
			require.Equal(t, tt.perInc, got)
		}
	}
	_, err = BaseRewardPerIncrement(11000, 0)
	require.ErrorContains(t, "active balance can't be 0", err)
	// Use a synthetic aggregate so the test need not allocate millions of validators.
	const total = 500_000_000 * pop
	for _, tt := range []struct {
		epoch  primitives.Epoch
		perInc uint64
	}{{10999, 9050}, {11000, 272}, {11001, 272}, {10999, 9050}} {
		slot := primitives.Slot(tt.epoch+1)*cfg.SlotsPerEpoch - 1
		s, err := state_native.New(&ethpb.BeaconStateFulu{
			Slot: slot, FinalizedCheckpoint: &ethpb.Checkpoint{Epoch: tt.epoch - 1},
			Validators: []*ethpb.Validator{{EffectiveBalance: 32 * pop}, {EffectiveBalance: 32 * pop}},
			Balances:   []uint64{32 * pop, 32 * pop},
		})
		require.NoError(t, err)
		base, err := BaseRewardWithTotalBalance(s, 0, total)
		require.NoError(t, err)
		require.Equal(t, 32*tt.perInc, base)
		bp := &precompute.Balance{ActiveCurrentEpoch: total, PrevEpochAttested: total, PrevEpochTargetAttested: total, PrevEpochHeadAttested: total}
		vp := []precompute.Validator{
			{IsActivePrevEpoch: true, CurrentEpochEffectiveBalance: 32 * pop, IsPrevEpochSourceAttester: true, IsPrevEpochTargetAttester: true, IsPrevEpochHeadAttester: true},
			{IsActivePrevEpoch: true, CurrentEpochEffectiveBalance: 32 * pop, InactivityScore: 4},
		}
		deltas, err := AttestationsDelta(s, bp, vp)
		require.NoError(t, err)
		require.Equal(t, AttDelta{SourceReward: base * 14 / 64, TargetReward: base * 26 / 64, HeadReward: base * 14 / 64}, deltas[0])
		require.Equal(t, AttDelta{SourcePenalty: base * 14 / 64, TargetPenalty: base * 26 / 64, InactivityPenalty: 32 * pop / cfg.InactivityPenaltyQuotientBellatrix}, deltas[1])
		_, err = ProcessRewardsAndPenaltiesPrecompute(s, bp, vp)
		require.NoError(t, err)
		require.Equal(t, uint64(32*pop)+deltas[0].SourceReward+deltas[0].TargetReward+deltas[0].HeadReward, s.Balances()[0])
		require.Equal(t, uint64(32*pop)-deltas[1].SourcePenalty-deltas[1].TargetPenalty-deltas[1].InactivityPenalty, s.Balances()[1])
		proposer, participant, err := SyncRewards(tt.epoch, total)
		require.NoError(t, err)
		require.Equal(t, tt.perInc*500_000_000*2/64/32/512, participant)
		require.Equal(t, participant/7, proposer)
	}
	require.Equal(t, uint64(6400), params.BeaconConfig().BaseRewardFactor)
}
