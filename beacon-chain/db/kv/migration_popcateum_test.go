package kv

import (
	"bytes"
	"testing"

	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	bolt "go.etcd.io/bbolt"
)

// A v3 finalized index mixes linked containers, a checkpoint, and raw markers.
func TestPopcateumLegacyFinalizedIndex(t *testing.T) {
	store := setupDB(t)
	ctx := t.Context()
	key := bytes.Repeat([]byte{0xff}, 32)
	cp, err := encode(ctx, &ethpb.Checkpoint{Epoch: 1, Root: bytes.Repeat([]byte{1}, 32)})
	if err != nil {
		t.Fatal(err)
	}
	err = store.db.Update(func(tx *bolt.Tx) error {
		if err := tx.Bucket(migrationsBucket).Delete(migrationFinalizedParent); err != nil {
			return err
		}
		b := tx.Bucket(finalizedBlockRootsIndexBucket)
		if err := b.Put(previousFinalizedCheckpointKey, cp); err != nil {
			return err
		}
		return b.Put(key, containerFinalizedButNotCanonical)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateFinalizedParent(ctx, store.db); err != nil {
		t.Fatal(err)
	}
	err = store.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(finalizedBlockRootsIndexBucket)
		if !bytes.Equal(b.Get(key), containerFinalizedButNotCanonical) || !bytes.Equal(b.Get(previousFinalizedCheckpointKey), cp) {
			t.Fatal("migration rewrote legacy metadata")
		}
		if err := tx.Bucket(migrationsBucket).Delete(migrationFinalizedParent); err != nil {
			return err
		}
		return b.Put(key, []byte{0xde, 0xad})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = migrateFinalizedParent(ctx, store.db); err == nil {
		t.Fatal("unrecognized corrupt container was accepted")
	}
}
