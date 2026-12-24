package initialsync

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/das"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	tree "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/doubly-linked-tree"
	fc "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/types"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	pb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/paulbellamy/ratecounter"
)

// Exercise real fork choice while substituting the state transition and the execution client.
type replayChain struct {
	savedHeadChain
	fork    *tree.ForkChoice
	batches int
}

func (c *replayChain) HasBlock(_ context.Context, root [32]byte) bool { return c.fork.HasNode(root) }
func (c *replayChain) HasFullNode(root [32]byte) bool                 { return c.fork.HasFullNode(root) }
func (c *replayChain) ReceiveBlockBatch(ctx context.Context, batch []blocks.ROBlock, envelopes []interfaces.ROSignedExecutionPayloadEnvelope, _ das.AvailabilityChecker) error {
	c.batches++
	full := make(map[[32]byte]bool)
	for _, signed := range envelopes {
		env, err := signed.Envelope()
		if err != nil {
			return err
		}
		if env.BeaconBlockRoot() == batch[0].Block().ParentRoot() {
			if err := c.fork.InsertPayload(env); err != nil {
				return err
			}
			continue
		}
		full[env.BeaconBlockRoot()] = true
	}
	nodes := make([]*fc.BlockAndCheckpoints, 0, len(batch))
	for _, b := range batch {
		nodes = append(nodes, &fc.BlockAndCheckpoints{Block: b, JustifiedCheckpoint: &pb.Checkpoint{}, FinalizedCheckpoint: &pb.Checkpoint{}, HasPayload: full[b.Root()]})
	}
	return c.fork.InsertChain(ctx, nodes)
}

func TestGloasRestartReplay(t *testing.T) {
	ctx := t.Context()
	store := dbtest.SetupDB(t)
	var parent, parentHash [32]byte
	var branch []blocks.ROBlock
	signed := make(map[[32]byte]*pb.SignedExecutionPayloadEnvelope)
	// Include a missed slot and a stored but unselected payload at a 32-block batch boundary.
	for i := 0; i <= 35; i++ {
		slot := primitives.Slot(2176 + i)
		if i >= 12 {
			slot++
		}
		hash := [32]byte{byte(i + 1)}
		b := util.NewBeaconBlockGloas()
		b.Block.Slot = slot
		b.Block.ParentRoot = append([]byte(nil), parent[:]...)
		bid := b.Block.Body.SignedExecutionPayloadBid.Message
		bid.Slot, bid.ParentBlockHash, bid.BlockHash = slot, append([]byte(nil), parentHash[:]...), hash[:]
		bid.ParentBlockRoot = b.Block.ParentRoot
		sb, err := blocks.NewSignedBeaconBlock(b)
		require.NoError(t, err)
		ro, err := blocks.NewROBlock(sb)
		require.NoError(t, err)
		require.NoError(t, store.SaveBlock(ctx, sb))
		env := makeEnvelopeForRoot(t, slot, ro.Root(), hash, parentHash).Proto().(*pb.SignedExecutionPayloadEnvelope)
		env.Message.ParentBeaconBlockRoot = b.Block.ParentRoot
		signed[ro.Root()] = env
		require.NoError(t, store.SaveExecutionPayloadEnvelope(ctx, env))
		branch = append(branch, ro)
		parent = ro.Root()
		if i != 32 {
			parentHash = hash
		}
	}
	tip := branch[len(branch)-1]
	require.NoError(t, store.SaveStateSummary(ctx, &pb.StateSummary{Root: tip.RootSlice(), Slot: tip.Block().Slot()}))
	require.NoError(t, store.SaveHeadBlockRoot(ctx, tip.Root()))
	for _, tc := range []struct{ name, want string }{
		{"blocks only", "invalid parent root"},
		{"recover selected payloads", ""},
		{"orphan in skipped slot", ""},
		{"competing slot", "ambiguous or incomplete"},
		{"disconnected orphan", "ambiguous or incomplete"},
		{"execution client unavailable", "execution unavailable"},
		{"wrong execution payload", "reconstructed payload mismatch"},
		{"execution payload unavailable", "reconstructed payload mismatch"},
		{"stored bid mismatch", "stored envelope does not match bid"},
		{"missing stored envelope", "missing saved execution payload envelope"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chain := &replayChain{fork: tree.New()}
			chain.finalized = branch[0].Root()
			require.NoError(t, chain.fork.InsertChain(ctx, []*fc.BlockAndCheckpoints{{Block: branch[0], JustifiedCheckpoint: &pb.Checkpoint{}, FinalizedCheckpoint: &pb.Checkpoint{}}}))
			if tc.name == "blocks only" {
				require.ErrorContains(t, tc.want, chain.ReceiveBlockBatch(ctx, branch[1:], nil, nil))
				return
			}
			var orphan [32]byte
			switch tc.name {
			case "orphan in skipped slot", "competing slot", "disconnected orphan":
				parent := branch[11].Root()
				slot := branch[11].Block().Slot() + 1
				if tc.name == "competing slot" {
					slot++
				}
				if tc.name == "disconnected orphan" {
					parent = [32]byte{99}
				}
				b := util.NewBeaconBlockGloas()
				b.Block.Slot, b.Block.ParentRoot = slot, parent[:]
				bid := b.Block.Body.SignedExecutionPayloadBid.Message
				bid.Slot, bid.ParentBlockRoot, bid.BlockHash[0] = slot, parent[:], 99
				sb, err := blocks.NewSignedBeaconBlock(b)
				require.NoError(t, err)
				orphan, err = sb.Block().HashTreeRoot()
				require.NoError(t, err)
				require.NoError(t, store.SaveBlock(ctx, sb))
				t.Cleanup(func() { require.NoError(t, store.DeleteBlock(ctx, orphan)) })
			}
			if tc.name == "missing stored envelope" {
				root := branch[33].Root()
				require.NoError(t, store.DeleteExecutionPayloadEnvelope(ctx, root))
				t.Cleanup(func() { require.NoError(t, store.SaveExecutionPayloadEnvelope(ctx, signed[root])) })
			}
			cfg := &Config{DB: store, Chain: chain, P2P: p2ptest.NewTestP2P(t)}
			if tc.name == "stored bid mismatch" {
				root := branch[1].Root()
				corrupt := makeEnvelopeForRoot(t, 2177, root, [32]byte{99}, [32]byte{1}).Proto().(*pb.SignedExecutionPayloadEnvelope)
				require.NoError(t, store.SaveExecutionPayloadEnvelope(ctx, corrupt))
				t.Cleanup(func() { require.NoError(t, store.SaveExecutionPayloadEnvelope(ctx, signed[root])) })
			}
			calls := 0
			cfg.ReconstructPayloads = func(_ context.Context, hashes [][32]byte) (map[[32]byte]*enginev1.ExecutionPayloadGloas, error) {
				calls++
				if tc.name == "execution client unavailable" {
					return nil, errors.New("execution unavailable")
				}
				out := make(map[[32]byte]*enginev1.ExecutionPayloadGloas)
				for _, hash := range hashes {
					i := int(hash[0]) - 1
					if i == 32 {
						return nil, errors.New("unselected payload requested")
					}
					switch tc.name {
					case "wrong execution payload":
						i = 2
					case "execution payload unavailable":
						continue
					}
					out[hash] = signed[branch[i].Root()].Message.Payload
				}
				return out, nil
			}
			s := &Service{ctx: ctx, cfg: cfg, counter: ratecounter.NewRateCounter(counterSeconds * time.Second), genesisTime: time.Now().Add(-12 * time.Hour)}
			err := s.replaySavedHead(ctx)
			if tc.want != "" {
				require.ErrorContains(t, tc.want, err)
				require.Equal(t, 0, chain.batches)
				return
			}
			require.NoError(t, err)
			require.Equal(t, 2, chain.batches)
			require.Equal(t, 2, calls)
			if tc.name == "orphan in skipped slot" {
				require.Equal(t, false, chain.fork.HasNode(orphan))
			}
			for i, b := range branch {
				require.Equal(t, true, chain.fork.HasNode(b.Root()))
				require.Equal(t, i != 32, chain.fork.HasFullNode(b.Root()))
			}
		})
	}
}
