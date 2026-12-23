package altair

import (
	"sort"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

//go:generate python3 ../../../tools/popsicle/generate.py

// rewardFactor uses the processing epoch, including when settling previous-epoch votes.
func rewardFactor(cfg *params.BeaconChainConfig, epoch primitives.Epoch, activeBalance uint64) uint64 {
	if !cfg.HasPopsicleFork() || cfg.PopsicleForkEpoch == cfg.FarFutureEpoch || epoch < cfg.PopsicleForkEpoch {
		return cfg.BaseRewardFactor
	}
	stake := activeBalance / cfg.EffectiveBalanceIncrement
	if stake <= params.PopsicleStartPOP {
		return params.PopsicleInitialFactor
	}
	if stake >= params.PopsicleStablePOP {
		return params.PopsicleStableFactor
	}
	// Count every threshold reached by this state, independent of the previous peak.
	steps := sort.Search(len(popsicleThresholds), func(i int) bool {
		return uint64(popsicleThresholds[i]) > stake
	})
	return params.PopsicleInitialFactor - uint64(steps)
}
