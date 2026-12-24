#!/usr/bin/env bash
# Package a local release tag without changing the caller's checkout.
set -euo pipefail

tag=${1:-}
if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ || $# -gt 2 ]]; then
  echo "Usage: $0 vMAJOR.MINOR.PATCH [arm64|amd64]" >&2
  exit 2
fi

cd "$(git rev-parse --show-toplevel)"
commit=$(git rev-parse --verify "refs/tags/$tag^{commit}")
os=$(go env GOHOSTOS)
host=$(go env GOHOSTARCH)
arch=${2:-$host}
export GOOS="$os" GOARCH="$arch" CGO_ENABLED=1
export CGO_CFLAGS='-O2 -g -gdwarf-4 -D__BLST_PORTABLE__'
version_pkg=github.com/OffchainLabs/prysm/v7/runtime/version
ldflags="-linkmode=external -X $version_pkg.gitTag=$tag -X $version_pkg.gitCommit=$commit"
ldflags+=" -X $version_pkg.buildDate=$(git show -s --format=%cI "$commit") -X $version_pkg.buildDateUnix=$(git show -s --format=%ct "$commit")"
tags=""
exe=poprysm
case "$os/$arch" in
  darwin/arm64|darwin/amd64)
    export MACOSX_DEPLOYMENT_TARGET=11.0 COPYFILE_DISABLE=1
    cpu=$arch
    if [[ "$arch" == amd64 ]]; then cpu=x86_64; fi
    if [[ "$arch" != "$host" ]]; then
      export CC="clang -arch $cpu" CXX="clang++ -arch $cpu"
    fi
    ;;
  linux/amd64|linux/arm64) ldflags+=" -extldflags=-static"; tags=netgo,osusergo ;;
  windows/amd64) ldflags+=" -extldflags=-static"; exe=poprysm.exe ;;
  *) echo "Unsupported target $os/$arch" >&2; exit 2 ;;
esac
if [[ "$os" != darwin && "$arch" != "$host" ]]; then
  echo "Use a native $os/$arch runner" >&2
  exit 2
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git -c advice.detachedHead=false clone --quiet --shared --branch "$tag" . "$tmp/src"
asset="poprysm-$os-$arch-${tag#v}"
(
  cd "$tmp/src"
  test "$(git rev-parse HEAD)" = "$commit"
  if [[ "$arch" == "$host" ]]; then
    go test -mod=readonly -ldflags "$ldflags" -tags "${tags:+$tags,}develop" \
      ./cmd/poprysm ./beacon-chain/node/registration ./beacon-chain/core/electra \
      ./beacon-chain/core/altair ./beacon-chain/rpc/eth/config ./beacon-chain/rpc/eth/rewards \
      ./beacon-chain/p2p/types ./config/params ./genesis ./crypto/bls/blst ./validator/keymanager/derived \
      -run '^(TestCommand|TestBeaconDNSBootnodes|TestUnmarshalConfigCRLF|TestPopsicleConfig|TestPopsicleThresholds|TestPopsicleRewards|TestPopsicleAttestationRewards|TestPoppingSpec|TestPoppingConfig|TestPoppingPendingDeposits|TestPoppingWireTypes|TestPopcateumProductionGenesisAndSchedule|TestPopcateumEmptySlotForkTransitions|TestSignVerify|TestDerivationFromSeed)$'
  fi
  go build -mod=readonly -buildvcs=true -trimpath -ldflags "-s -w $ldflags" -tags "$tags" -o "package/$exe" ./cmd/poprysm
  if [[ "$os" == darwin ]]; then
    lipo -verify_arch "$cpu" "package/$exe"
  fi
  if [[ "$arch" == "$host" ]]; then
    test "$(./package/"$exe" --version)" = "Poprysm/$tag/$commit (Prysm v7.5.0-rc.2)"
    ./package/"$exe" beacon --help > /dev/null
    ./package/"$exe" validator --help > /dev/null
  else
    echo "Cross-built $os/$arch. Run smoke tests on a native host before publishing." >&2
  fi
  cp README.md LICENSE.md TERMS_OF_SERVICE.md package/
  cd package
  if [[ "$os" == windows ]]; then
    7z a -tzip "$tmp/$asset.zip" "$exe" README.md LICENSE.md TERMS_OF_SERVICE.md
  else
    tar -czf "$tmp/$asset.tar.gz" "$exe" README.md LICENSE.md TERMS_OF_SERVICE.md
  fi
)
mkdir -p dist
mv "$tmp/$asset".* dist/
