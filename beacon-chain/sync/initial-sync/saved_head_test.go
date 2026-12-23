package initialsync

import (
	"context"
	"errors"
	"testing"
	"time"

	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/das"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/peers"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	types "github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/paulbellamy/ratecounter"
)

type savedHeadChain struct {
	blockchainService
	finalized [32]byte
	replayed  int
}

func (c *savedHeadChain) HeadSlot() types.Slot                           { return 2176 }
func (c *savedHeadChain) CurrentSlot() types.Slot                        { return 2345 }
func (c *savedHeadChain) HeadRoot(context.Context) ([]byte, error)       { return c.finalized[:], nil }
func (c *savedHeadChain) HasBlock(_ context.Context, root [32]byte) bool { return root == c.finalized }
func (c *savedHeadChain) FinalizedCheckpt() *ethpb.Checkpoint {
	return &ethpb.Checkpoint{Epoch: 68, Root: c.finalized[:]}
}
func (c *savedHeadChain) ReceiveBlockBatch(_ context.Context, b []blocks.ROBlock, _ []interfaces.ROSignedExecutionPayloadEnvelope, _ das.AvailabilityChecker) error {
	c.replayed += len(b)
	return errors.New("state transition rejected")
}

func TestReplaySavedHeadChecksAncestry(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		replayed      int
	}{
		{"alternate stored block", "ambiguous or incomplete", 0},
		{"stale saved head", "", 0},
		{"ambiguous tip", "", 0},
		{"gap in ancestry", "ambiguous or incomplete", 0},
		{"invalid transition", "state transition rejected", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := dbtest.SetupDB(t)
			chain := &savedHeadChain{finalized: [32]byte{1}}
			save := func(slot types.Slot, parent [32]byte, proposer types.ValidatorIndex) [32]byte {
				t.Helper()
				pb := util.NewBeaconBlock()
				pb.Block.Slot, pb.Block.ParentRoot, pb.Block.ProposerIndex = slot, parent[:], proposer
				b, err := blocks.NewSignedBeaconBlock(pb)
				require.NoError(t, err)
				root, err := b.Block().HashTreeRoot()
				require.NoError(t, err)
				require.NoError(t, store.SaveBlock(ctx, b))
				return root
			}
			anchor := save(2177, chain.finalized, 1)
			parent := anchor
			if tc.name == "gap in ancestry" {
				parent = [32]byte{9}
			}
			tip := save(2180, parent, 2) // Two missed slots are valid.
			if tc.name == "alternate stored block" {
				save(2177, chain.finalized, 3)
			}
			if tc.name == "stale saved head" {
				save(2181, tip, 4)
			}
			if tc.name == "ambiguous tip" {
				save(2180, parent, 5)
			}
			require.NoError(t, store.SaveStateSummary(ctx, &ethpb.StateSummary{Root: tip[:], Slot: 2180}))
			require.NoError(t, store.SaveHeadBlockRoot(ctx, tip))
			s := &Service{
				ctx: ctx, counter: ratecounter.NewRateCounter(counterSeconds * time.Second),
				genesisTime: time.Now().Add(-12 * time.Hour),
				cfg:         &Config{DB: store, Chain: chain, P2P: p2ptest.NewTestP2P(t)},
			}
			err := s.replaySavedHead(ctx)
			if tc.message == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, tc.message, err)
			}
			require.Equal(t, tc.replayed, chain.replayed)
		})
	}
}

func TestPeersConfirmHeadRequiresLocalValidation(t *testing.T) {
	ctx := context.Background()
	previousFlags := flags.Get()
	cfg := *previousFlags
	cfg.MinimumSyncPeers = 1
	flags.Init(&cfg)
	t.Cleanup(func() { flags.Init(previousFlags) })
	store := dbtest.SetupDB(t)
	st, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, st.SetSlot(95))
	stateRoot, err := st.HashTreeRoot(ctx)
	require.NoError(t, err)
	b := util.NewBeaconBlock()
	b.Block.Slot, b.Block.StateRoot = 95, stateRoot[:]
	blk, err := blocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)
	root, err := blk.Block().HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, store.SaveBlock(ctx, blk))
	g := time.Now().Add(-time.Hour)
	justified := [32]byte{1}
	cp := &ethpb.Checkpoint{Epoch: 1, Root: justified[:]}
	chain := &mock.ChainService{
		State: st, Root: root[:], Genesis: g,
		FinalizedCheckPoint: cp, CurrentJustifiedCheckPoint: cp,
		ForkchoiceRoots: map[[32]byte]bool{justified: true}, OptimisticRoots: map[[32]byte]bool{},
	}
	net := p2ptest.NewTestP2P(t)
	clock := startup.NewClock(g, [32]byte{})
	svc := &Service{clock: clock, cfg: &Config{DB: store, Chain: chain, P2P: net}}
	digest := params.ForkDigest(slots.ToEpoch(clock.CurrentSlot()))
	id := peer.ID("observer")
	net.Peers().SetConnectionState(id, peers.Connected)
	net.Peers().SetChainState(id, &ethpb.StatusV2{ForkDigest: digest[:], HeadSlot: 95, HeadRoot: root[:], FinalizedEpoch: cp.Epoch, FinalizedRoot: cp.Root})
	require.Equal(t, true, svc.peersConfirmHead(ctx))
	since := time.Now().Add(time.Second)
	require.Equal(t, false, svc.peersConfirmHeadSince(ctx, since))
	conflict := peer.ID("dissent")
	net.Peers().SetConnectionState(conflict, peers.Connected)
	net.Peers().SetChainState(conflict, &ethpb.StatusV2{ForkDigest: digest[:], HeadSlot: 95, HeadRoot: make([]byte, 32), FinalizedEpoch: cp.Epoch, FinalizedRoot: cp.Root})
	since = time.Now()
	net.Peers().SetChainState(id, &ethpb.StatusV2{ForkDigest: digest[:], HeadSlot: 95, HeadRoot: root[:], FinalizedEpoch: cp.Epoch, FinalizedRoot: cp.Root})
	require.Equal(t, false, svc.peersConfirmHeadSince(ctx, since))
	net.Peers().SetConnectionState(conflict, peers.Disconnected)
	require.Equal(t, true, svc.peersConfirmHeadSince(ctx, since))
	// Retrying an empty slot requires a new confirmation, even for a locally valid head.
	q := newBlocksQueue(ctx, &blocksQueueConfig{chain: chain, p2p: net, clock: clock, mode: modeNonConstrained, highestExpectedSlot: 96})
	defer q.cancel()
	q.retryInterval = time.Millisecond
	q.confirmHead = svc.peersConfirmHeadSince
	require.Equal(t, false, q.waitForHead())
	q.confirmHead = func(ctx context.Context, since time.Time) bool {
		net.Peers().SetChainState(id, &ethpb.StatusV2{ForkDigest: digest[:], HeadSlot: 95, HeadRoot: root[:], FinalizedEpoch: cp.Epoch, FinalizedRoot: cp.Root})
		return svc.peersConfirmHeadSince(ctx, since)
	}
	require.Equal(t, true, q.waitForHead())
	chain.OptimisticRoots[root] = true
	require.Equal(t, false, q.waitForHead())
	require.Equal(t, false, svc.peersConfirmHead(ctx))
	chain.OptimisticRoots[root], chain.ForkchoiceRoots[justified] = false, false
	require.Equal(t, false, svc.peersConfirmHead(ctx))
	chain.ForkchoiceRoots[justified] = true
	require.NoError(t, st.SetGenesisTime(time.Unix(42, 0)))
	require.Equal(t, false, svc.peersConfirmHead(ctx))
}
