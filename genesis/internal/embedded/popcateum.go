package embedded

import (
	_ "embed"

	"github.com/OffchainLabs/prysm/v7/config/params"
)

var (
	//go:embed popcateum.ssz.snappy
	popcateumGenesisSSZ []byte
)

func init() {
	embeddedStates[params.PopcateumName] = &popcateumGenesisSSZ
}
