package initialsync

import (
	"context"
	"errors"

	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
	mock "github.com/prysmaticlabs/prysm/v3/beacon-chain/blockchain/testing"
	dbtest "github.com/prysmaticlabs/prysm/v3/beacon-chain/db/testing"
	"github.com/prysmaticlabs/prysm/v3/beacon-chain/forkchoice"
	"github.com/prysmaticlabs/prysm/v3/beacon-chain/p2p/peers"
	p2ptest "github.com/prysmaticlabs/prysm/v3/beacon-chain/p2p/testing"
	"github.com/prysmaticlabs/prysm/v3/cmd/beacon-chain/flags"
	"github.com/prysmaticlabs/prysm/v3/consensus-types/blocks"
	"github.com/prysmaticlabs/prysm/v3/consensus-types/interfaces"
	types "github.com/prysmaticlabs/prysm/v3/consensus-types/primitives"
	"github.com/prysmaticlabs/prysm/v3/network/forks"
	ethpb "github.com/prysmaticlabs/prysm/v3/proto/prysm/v1alpha1"
	"github.com/prysmaticlabs/prysm/v3/testing/require"
	"github.com/prysmaticlabs/prysm/v3/testing/util"
)

type savedHeadChain struct {
	blockchainService
	finalized [32]byte
	replayed  int
}

func (c *savedHeadChain) HeadSlot() types.Slot                     { return 2176 }
func (c *savedHeadChain) CurrentSlot() types.Slot                  { return 2345 }
func (c *savedHeadChain) HeadRoot(context.Context) ([]byte, error) { return c.finalized[:], nil }
func (c *savedHeadChain) ReceiveBlockBatch(_ context.Context, b []interfaces.SignedBeaconBlock, _ [][32]byte) error {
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
			s := &Service{ctx: ctx, cfg: &Config{DB: store, Chain: chain}}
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

type headValidation struct {
	forkchoice.ForkChoicer
	optimistic, knowsJustified bool
}

func (f *headValidation) IsOptimistic([32]byte) (bool, error) { return f.optimistic, nil }
func (f *headValidation) HasNode([32]byte) bool               { return f.knowsJustified }

func TestPeersConfirmHeadRequiresLocalValidation(t *testing.T) {
	ctx := context.Background()
	previousFlags := flags.Get()
	flags.Init(&flags.GlobalFlags{MinimumSyncPeers: 1})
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
	fc := &headValidation{knowsJustified: true}
	cp := &ethpb.Checkpoint{Epoch: 1, Root: make([]byte, 32)}
	chain := &mock.ChainService{State: st, Root: root[:], Genesis: g, FinalizedCheckPoint: cp, CurrentJustifiedCheckPoint: cp, ForkChoiceStore: fc}
	net := p2ptest.NewTestP2P(t)
	svc := &Service{cfg: &Config{DB: store, Chain: chain, P2P: net}}
	digest, err := forks.CreateForkDigest(g, chain.ValidatorsRoot[:])
	require.NoError(t, err)
	id := peer.ID("observer")
	net.Peers().SetConnectionState(id, peers.PeerConnected)
	net.Peers().SetChainState(id, &ethpb.Status{ForkDigest: digest[:], HeadSlot: 95, HeadRoot: root[:], FinalizedEpoch: cp.Epoch, FinalizedRoot: cp.Root})
	require.Equal(t, true, svc.peersConfirmHead(ctx))
	fc.optimistic = true
	require.Equal(t, false, svc.peersConfirmHead(ctx))
	fc.optimistic, fc.knowsJustified = false, false
	require.Equal(t, false, svc.peersConfirmHead(ctx))
	fc.knowsJustified = true
	require.NoError(t, st.SetGenesisTime(42))
	require.Equal(t, false, svc.peersConfirmHead(ctx))
}
