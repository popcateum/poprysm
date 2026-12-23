# Popsicle

Popsicle starts at epoch 11,000 with version `0x909ca70a`. Gpop installs the
builder contracts at the same boundary. Gloas (`0x909ca70b`) and Amsterdam
start at epoch 11,010. Existing validators keep their keys and deposits.
The reward change does not add any BeaconState fields.

## Consensus rule

Use the **state's processing epoch**, including on replays. Until activation,
the static base factor remains 6,400. On entry to epoch E, the existing
`fork` field changes from Popping to Popsicle. The Fulu schema stays in use.
Starting at E, all block and epoch processing uses the new factor. In particular,
E−1 votes settled at the end of E use the new rule. Inactivity scores and
slashing calculations are unchanged. Later forks inherit this reward policy.

Let S be the sum of active validator effective balances in whole POP.
Pending deposits, past peaks and wall clock time are excluded. Exits change S
when they take effect. The same S gives the same factor in both directions.

* Through 40,000,000 POP, use 6,400.
* From 500,000,000 POP, use 193. The square-root denominator still uses the full
  active balance. The validator APR continues to decrease with stake.
* In between, use the integer thresholds generated from this curve.

```text
x = (S - 40,000,000) / 460,000,000
z = x × sqrt(x)
w = z² × (3 - 2z)
raw = 6400 × (0.045 × sqrt(S × 10⁹) / (6400 × 164250)) ^ w
factor = max(194, floor(raw + 0.5))
```

The 194 lower bound prevents a small reversal near the end of the curve.
Rounding makes the first change at 48,163,004 POP. The final step to 193
occurs at exactly 500,000,000 POP. The static BASE_REWARD_FACTOR returned by
the spec API remains 6400. The effective factor equals 6400 minus the number
of thresholds less than or equal to S. The generated Go table is the runtime
source of truth. Nodes perform no floating point calculation or file access.

## Verification

From the repository root, regenerate with Python 3.10+ and check for drift.

```sh
python3 tools/popsicle/generate.py
git diff --exit-code -- beacon-chain/core/altair/popsicle_thresholds.go
bazel test //config/params/... //genesis/... //beacon-chain/core/altair/... \
  //beacon-chain/core/transition/... //beacon-chain/p2p/types/... \
  //beacon-chain/rpc/eth/config/... //beacon-chain/rpc/eth/rewards/... \
  --keep_going --test_output=errors --flaky_test_attempts=3 --build_tests_only
```

The accelerated genesis test uses Popping at epoch 7, Popsicle at 8 and
Gloas at 9. The production schedule test checks epochs 10,999 through
11,011 at the boundaries. Keep signed fork versions consistent across the
beacon node, validator, external signer, Gpop light client and any custom
chain files. Old unscheduled chain files need updating before epoch 11,000.
