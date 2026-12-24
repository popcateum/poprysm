package initialsync

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/filters"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	types "github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	pb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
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
		log.WithField("savedSlot", end).WithField("highestSlot", highest).WithField("tipCount", len(tips)).
			Info("Saved head is not the unique latest stored block, waiting for peer sync")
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
	if len(parent) != 32 {
		return fmt.Errorf("invalid saved branch anchor length %d", len(parent))
	}
	anchor := bytesutil.ToBytes32(parent)
	storedCount := len(roots)
	roots, full, err := s.savedBranch(ctx, roots, start, end, anchor, tip)
	if err != nil {
		return err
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
		var envelopes []interfaces.ROSignedExecutionPayloadEnvelope
		if len(full) != 0 {
			selected := make([][32]byte, 0, len(batch)+1)
			if i == 0 && full[anchor] != nil {
				selected = append(selected, anchor)
			}
			for _, root := range roots[i:stop] {
				if full[root] != nil {
					selected = append(selected, root)
				}
			}
			envelopes, err = s.savedEnvelopes(ctx, selected, full)
			if err != nil {
				return fmt.Errorf("recovering saved Gloas payloads: %w", err)
			}
		}
		if _, err := s.processBatchedBlocks(ctx, batch, envelopes, s.cfg.Chain.ReceiveBlockBatch); err != nil {
			return fmt.Errorf("revalidating saved blocks: %w", err)
		}
	}
	log.WithField("skippedSideBlocks", storedCount-len(roots)).WithField("recoveredEnvelopes", len(full)).Infof("Revalidated %d stored blocks from slot %d through saved head %d (%#x)", len(roots), start, end, tip)
	return nil
}

// savedBranch checks the entire slot index before replay. A Gloas block may
// have been saved and later orphaned at a skipped slot. Follow the unique
// saved tip through its parent roots, never the order of DB writes. Reject
// competing blocks at the same slot, missing ancestors and disconnected forks.
func (s *Service) savedBranch(ctx context.Context, roots [][32]byte, start, end types.Slot, anchor, tip [32]byte) ([][32]byte, map[[32]byte]interfaces.ROExecutionPayloadBid, error) {
	type link struct {
		parent [32]byte
		bid    interfaces.ROExecutionPayloadBid
	}
	index := make(map[[32]byte]link, len(roots))
	previous, last := start, anchor
	for _, root := range roots {
		b, err := s.cfg.DB.Block(ctx, root)
		if err != nil {
			return nil, nil, err
		}
		if b == nil || b.IsNil() {
			return nil, nil, fmt.Errorf("missing stored block %#x", root)
		}
		msg := b.Block()
		r, err := msg.HashTreeRoot()
		if err != nil {
			return nil, nil, err
		}
		parent := msg.ParentRoot()
		_, linked := index[parent]
		if msg.Slot() <= previous || r != root || root == anchor ||
			(parent != last && (b.Version() < version.Gloas || (!linked && parent != anchor))) {
			return nil, nil, fmt.Errorf("ambiguous or incomplete stored branch at slot %d", msg.Slot())
		}
		entry := link{parent: parent}
		if b.Version() >= version.Gloas {
			entry.bid, err = msg.Body().ExecutionPayloadBid()
			if err != nil {
				return nil, nil, err
			}
			if entry.bid == nil || entry.bid.IsNil() || entry.bid.ParentBlockRoot() != parent || entry.bid.Slot() != msg.Slot() {
				return nil, nil, fmt.Errorf("invalid stored execution bid at slot %d", msg.Slot())
			}
		}
		index[root] = entry
		previous, last = msg.Slot(), root
	}
	if previous != end || last != tip {
		return nil, nil, fmt.Errorf("stored branch does not end at saved head %#x", tip)
	}
	// Every edge points to an earlier entry or the anchor. Only the saved
	// head's ancestors are candidates for the normal block and signature checks.
	branch := make([][32]byte, 0, len(roots))
	full := make(map[[32]byte]interfaces.ROExecutionPayloadBid)
	for root := tip; root != anchor; {
		branch = append(branch, root)
		entry := index[root]
		root = entry.parent
		if entry.bid == nil {
			continue
		}
		if len(branch) == 1 {
			// A missing tip envelope cannot be resolved without a child.
			full[tip] = entry.bid
		}
		parentBid := index[root].bid
		if root == anchor {
			base, err := s.cfg.DB.Block(ctx, anchor)
			if err != nil {
				return nil, nil, err
			}
			if base == nil || base.IsNil() {
				return nil, nil, fmt.Errorf("missing saved anchor %#x", anchor)
			}
			if base.Version() >= version.Gloas {
				parentBid, err = base.Block().Body().ExecutionPayloadBid()
				if err != nil {
					return nil, nil, err
				}
			}
		}
		if parentBid == nil {
			continue
		}
		switch entry.bid.ParentBlockHash() {
		case parentBid.BlockHash():
			if root != anchor || !s.cfg.Chain.HasFullNode(anchor) {
				full[root] = parentBid
			}
		case parentBid.ParentBlockHash():
			// The child selected the empty variant of this parent.
		default:
			return nil, nil, fmt.Errorf("inconsistent saved execution ancestry at slot %d", entry.bid.Slot())
		}
	}
	slices.Reverse(branch)
	for root := range full {
		if !s.cfg.DB.HasExecutionPayloadEnvelope(ctx, root) {
			return nil, nil, fmt.Errorf("missing saved execution payload envelope for %#x", root)
		}
	}
	return branch, full, nil
}

// Reconstruct one batch via the same execution API used by the envelopes-by-range RPC.
// Bind each result to the original bid and restore the signed envelopes in chain order.
func (s *Service) savedEnvelopes(ctx context.Context, roots [][32]byte, bids map[[32]byte]interfaces.ROExecutionPayloadBid) ([]interfaces.ROSignedExecutionPayloadEnvelope, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	if s.cfg.ReconstructPayloads == nil {
		return nil, fmt.Errorf("execution reconstructor unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, params.BeaconConfig().SlotDuration())
	defer cancel()
	stored := make([]*pb.SignedBlindedExecutionPayloadEnvelope, len(roots))
	hashes := make([][32]byte, len(roots))
	for i, root := range roots {
		blinded, err := s.cfg.DB.ExecutionPayloadEnvelope(ctx, root)
		if err != nil {
			return nil, err
		}
		bid := bids[root]
		m := blinded.GetMessage()
		if m == nil || !bytes.Equal(m.BeaconBlockRoot, root[:]) ||
			bytesutil.ToBytes32(m.BlockHash) != bid.BlockHash() || m.Slot != bid.Slot() ||
			bytesutil.ToBytes32(m.ParentBlockHash) != bid.ParentBlockHash() ||
			bytesutil.ToBytes32(m.ParentBeaconBlockRoot) != bid.ParentBlockRoot() || m.BuilderIndex != bid.BuilderIndex() {
			return nil, fmt.Errorf("stored envelope does not match bid for %#x", root)
		}
		stored[i], hashes[i] = blinded, bid.BlockHash()
	}
	payloads, err := s.cfg.ReconstructPayloads(ctx, hashes)
	if err != nil {
		return nil, fmt.Errorf("reconstructing execution payloads: %w", err)
	}
	envelopes := make([]interfaces.ROSignedExecutionPayloadEnvelope, 0, len(roots))
	for i, blinded := range stored {
		m := blinded.Message
		payload := payloads[hashes[i]]
		if payload == nil || !bytes.Equal(payload.BlockHash, m.BlockHash) ||
			!bytes.Equal(payload.ParentHash, m.ParentBlockHash) || payload.SlotNumber != m.Slot {
			return nil, fmt.Errorf("reconstructed payload mismatch for %#x", roots[i])
		}
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(&pb.SignedExecutionPayloadEnvelope{
			Signature: blinded.Signature,
			Message: &pb.ExecutionPayloadEnvelope{
				Payload: payload, ExecutionRequests: m.ExecutionRequests, BuilderIndex: m.BuilderIndex,
				BeaconBlockRoot: m.BeaconBlockRoot, ParentBeaconBlockRoot: m.ParentBeaconBlockRoot,
			},
		})
		if err != nil {
			return nil, err
		}
		envelopes = append(envelopes, wrapped)
	}
	return envelopes, nil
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
