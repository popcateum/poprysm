package params

import (
	_ "embed"

	"github.com/ethereum/go-ethereum/common"
)

// PopcateumGenesisTime is the genesis timestamp of the live beacon chain.
const PopcateumGenesisTime int64 = 1795942338
const PopcateumName = "popcateum-mainnet"

var PopcateumValidatorsRoot = [32]byte(common.HexToHash("0x4ac30c0a8a8e768aa9c1d22ce6cc750dccc5dd7e36d6914c98a72e2b6a93c6d8"))

// PopcateumBeaconTree pins the DNS signing identity for mainnet consensus peers.
const PopcateumBeaconTree = "enrtree://AMVCH6ISHC33MN3PWJGWHBOXO27RCSARNN42MBEME2EC7I62TNATK@beacon.popdisco.popcateum.org"

// PopcateumBeaconFallback is used when the signed list is unavailable.
const PopcateumBeaconFallback = "enr:-MK4QLMK6CyCrESpDJOuNVxurfMiB2TunX-IE3BDMkFFAPyPLuYmTFZI7pUdSI6-hdPw2LN78XU2iqrIJKnN6CI1TBKGAaImRM05h2F0dG5ldHOIAAAAAAAAAACEZXRoMpCSnGZikJynAQEAAAAAAAAAgmlkgnY0gmlwhN5sFW-Jc2VjcDI1NmsxoQIdNfR1G_wmC0ILRdYmaeNjTQi6UV2nwJB1_A226gs_l4hzeW5jbmV0cwCDdGNwgoDog3VkcIJ9AA"

//go:embed popcateum.yaml
var popcateumMainnet []byte

func PopcateumConfig() (*BeaconChainConfig, error) {
	base := MainnetConfig()
	base.GenesisValidatorsRoot = PopcateumValidatorsRoot
	return UnmarshalConfig(popcateumMainnet, base)
}
