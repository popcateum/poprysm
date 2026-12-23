package params

import (
	_ "embed"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/ethereum/go-ethereum/common"
)

// PopcateumGenesisTime is the genesis timestamp of the live beacon chain.
const PopcateumGenesisTime int64 = 1795942338
const PopcateumName = "popcateum-mainnet"

// Popping meters finalized pending deposits independently of exit and consolidation churn.
const (
	PoppingMinDepositChurnLimit       primitives.Gwei = 2_048_000_000_000
	PoppingMaxDepositChurnLimit       primitives.Gwei = 8_192_000_000_000
	PoppingDepositChurnLimitQuotient                  = 512
	PoppingMaxPendingDepositsPerEpoch                 = 100
)

// Popsicle uses whole POP thresholds and a fixed 3/2 decay exponent.
const (
	PopsicleStartPOP      uint64 = 40_000_000
	PopsicleStablePOP     uint64 = 500_000_000
	PopsicleInitialFactor uint64 = 6400
	PopsicleStableFactor  uint64 = 193
)

// HasPopsicleFork reports whether the configuration defines a Popsicle version.
func (b *BeaconChainConfig) HasPopsicleFork() bool {
	return len(b.PopsicleForkVersion) == fieldparams.VersionLength
}

// HasPoppingFork reports whether the network schedules the Popcateum Fulu-compatible fork.
func (b *BeaconChainConfig) HasPoppingFork() bool {
	return len(b.PoppingForkVersion) == fieldparams.VersionLength
}

var PopcateumValidatorsRoot = [32]byte(common.HexToHash("0x4ac30c0a8a8e768aa9c1d22ce6cc750dccc5dd7e36d6914c98a72e2b6a93c6d8"))

// PopcateumBeaconTree pins the DNS signing identity for mainnet consensus peers.
const PopcateumBeaconTree = "enrtree://AMVCH6ISHC33MN3PWJGWHBOXO27RCSARNN42MBEME2EC7I62TNATK@beacon.popdisco.popcateum.org"

// PopcateumBeaconFallback is used when the signed list is unavailable.
const PopcateumBeaconFallback = "enr:-MK4QLMK6CyCrESpDJOuNVxurfMiB2TunX-IE3BDMkFFAPyPLuYmTFZI7pUdSI6-hdPw2LN78XU2iqrIJKnN6CI1TBKGAaImRM05h2F0dG5ldHOIAAAAAAAAAACEZXRoMpCSnGZikJynAQEAAAAAAAAAgmlkgnY0gmlwhN5sFW-Jc2VjcDI1NmsxoQIdNfR1G_wmC0ILRdYmaeNjTQi6UV2nwJB1_A226gs_l4hzeW5jbmV0cwCDdGNwgoDog3VkcIJ9AA"

//go:embed popcateum.yaml
var popcateumMainnet []byte

func PopcateumConfig() (*BeaconChainConfig, error) {
	return UnmarshalConfig(popcateumMainnet, nil)
}
