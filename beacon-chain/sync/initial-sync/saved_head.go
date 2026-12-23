package initialsync

import (
	"bytes"
	"context"
	"fmt"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/filters"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	types "github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	pb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// Restart initializes fork choice at the persisted finalized block. Revalidate
// its unambiguous local suffix using the same receiver as network initial sync.
// This does not mark the node synced or select a head from a peer's assertion.
func (s *Service) replaySavedHead(ctx context.Context) error {
	if s.cfg.DB == nil {
		return nil
	}
	reader, ok := s.cfg.DB.(interface {
		HeadBlock(context.Context) (interfaces.ReadOnlySignedBeaconBlock, error)
	})
	if !ok {
		return nil
	}
	head, err := reader.HeadBlock(ctx)
	if err != nil || head == nil || head.IsNil() {
		return err
	}
	start := s.cfg.Chain.HeadSlot()
	end := head.Block().Slot()
	if end <= start || end > s.cfg.Chain.CurrentSlot() {
		return nil
	}
	tip, err := head.Block().HashTreeRoot()
	if err != nil {
		return err
	}
	highest, tips, err := s.cfg.DB.HighestRootsBelowSlot(ctx, ^types.Slot(0))
	if err != nil {
		return err
	}
	if highest != end || len(tips) != 1 || tips[0] != tip {
		// Normal peer sync resolves newer or competing blocks.
		return nil
	}
	roots, err := s.cfg.DB.BlockRoots(ctx, filters.NewFilter().SetStartSlot(start+1).SetEndSlot(end))
	if err != nil {
		return err
	}
	parent, err := s.cfg.Chain.HeadRoot(ctx)
	if err != nil {
		return err
	}
	// Check the entire ancestry before passing any part of it to fork choice.
	previous := start
	for _, root := range roots {
		b, err := s.cfg.DB.Block(ctx, root)
		if err != nil {
			return err
		}
		if b == nil || b.IsNil() {
			return fmt.Errorf("missing stored block %#x", root)
		}
		msg := b.Block()
		r, err := msg.HashTreeRoot()
		if err != nil {
			return err
		}
		p := msg.ParentRoot()
		if msg.Slot() <= previous || r != root || !bytes.Equal(parent, p[:]) {
			return fmt.Errorf("ambiguous or incomplete stored branch at slot %d", msg.Slot())
		}
		previous, parent = msg.Slot(), r[:]
	}
	if previous != end || !bytes.Equal(parent, tip[:]) {
		return fmt.Errorf("stored branch does not end at saved head %#x", tip)
	}
	const batchSize = 32
	for i := 0; i < len(roots); i += batchSize {
		stop := i + batchSize
		if stop > len(roots) {
			stop = len(roots)
		}
		batch := make([]blocks.BlockWithROSidecars, 0, stop-i)
		for _, root := range roots[i:stop] {
			b, err := s.cfg.DB.Block(ctx, root)
			if err != nil {
				return err
			}
			if b == nil || b.IsNil() {
				return fmt.Errorf("missing stored block %#x during replay", root)
			}
			ro, err := blocks.NewROBlockWithRoot(b, root)
			if err != nil {
				return err
			}
			batch = append(batch, blocks.BlockWithROSidecars{Block: ro})
		}
		if _, err := s.processBatchedBlocks(ctx, batch, nil, s.cfg.Chain.ReceiveBlockBatch); err != nil {
			return fmt.Errorf("revalidating saved blocks: %w", err)
		}
	}
	log.Infof("Revalidated %d stored blocks from slot %d through saved head %d (%#x)", len(roots), start, end, tip)
	return nil
}

func (s *Service) peersConfirmHead(ctx context.Context) bool {
	return s.peersConfirmHeadSince(ctx, time.Time{})
}

func (s *Service) peersConfirmHeadSince(ctx context.Context, since time.Time) bool {
	chain := s.cfg.Chain
	slot := chain.HeadSlot()
	if slot == 0 || slot > chain.CurrentSlot() || s.cfg.P2P == nil || s.cfg.DB == nil {
		return false
	}
	head, err := chain.HeadRoot(ctx)
	if err != nil || len(head) != 32 {
		return false
	}
	cp := chain.FinalizedCheckpt()
	if cp == nil || len(cp.Root) != 32 {
		return false
	}
	digest := params.ForkDigest(slots.ToEpoch(s.clock.CurrentSlot()))
	status := &pb.StatusV2{ForkDigest: digest[:], HeadSlot: slot, HeadRoot: head, FinalizedEpoch: cp.Epoch, FinalizedRoot: cp.Root}
	cfg := params.BeaconConfig()
	epoch := time.Duration(cfg.SlotsPerEpoch) * cfg.SlotDuration()
	peers, minimum := s.cfg.P2P.Peers(), flags.Get().MinimumSyncPeers
	// Keep dissent from the entire epoch visible even when requiring newer confirmations.
	if !peers.ConfirmedHead(status, minimum, time.Now().Add(-epoch)) ||
		(!since.IsZero() && !peers.ConfirmedHead(status, minimum, since)) {
		return false
	}
	// A stale head pointer must not hide later blocks already on disk. The
	// index alone is insufficient: the agreed root must be execution-valid in
	// local fork choice and the locally computed state must match its header.
	highest, roots, err := s.cfg.DB.HighestRootsBelowSlot(ctx, ^types.Slot(0))
	if err != nil || highest != slot || len(roots) != 1 || !bytes.Equal(roots[0][:], head) {
		return false
	}
	justified := chain.CurrentJustifiedCheckpt()
	if justified == nil || (justified.Epoch != 0 && (len(justified.Root) != 32 || !chain.HasNode(bytesutil.ToBytes32(justified.Root)))) {
		return false
	}
	checker, ok := chain.(interface {
		IsOptimisticForRoot(context.Context, [32]byte) (bool, error)
	})
	if !ok {
		return false
	}
	optimistic, err := checker.IsOptimisticForRoot(ctx, roots[0])
	if err != nil || optimistic {
		return false
	}
	b, err := s.cfg.DB.Block(ctx, roots[0])
	if err != nil || b == nil || b.IsNil() {
		return false
	}
	root, err := b.Block().HashTreeRoot()
	if err != nil || root != roots[0] {
		return false
	}
	st, err := chain.HeadState(ctx)
	if err != nil || st == nil || st.IsNil() || st.Slot() != slot {
		return false
	}
	stateRoot, err := st.HashTreeRoot(ctx)
	return err == nil && stateRoot == b.Block().StateRoot()
}
