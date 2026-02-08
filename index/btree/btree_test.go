package btree

import (
	"os"
	"testing"

	"github.com/microdb/microdb-go/internal/types"
	"github.com/microdb/microdb-go/storage/buffer"
	"github.com/microdb/microdb-go/storage/disk"
)

func setupTestBTree(t *testing.T) (*BTree, func()) {
	tmpFile := "test_btree.db"

	dm, err := disk.NewDiskManager(tmpFile)
	if err != nil {
		t.Fatalf("failed to create disk manager: %v", err)
	}

	bp := buffer.NewBufferPool(100, dm)

	bt, err := NewBTree("test_idx", types.TypeInt, bp)
	if err != nil {
		t.Fatalf("failed to create B+ tree: %v", err)
	}

	cleanup := func() {
		bp.FlushAllPages()
		dm.Close()
		os.Remove(tmpFile)
	}

	return bt, cleanup
}

func TestBTreeInsertAndSearch(t *testing.T) {
	bt, cleanup := setupTestBTree(t)
	defer cleanup()

	// Insert some key-value pairs
	testCases := []struct {
		key int64
		rid types.RecordID
	}{
		{10, types.RecordID{PageID: 1, SlotID: 0}},
		{5, types.RecordID{PageID: 1, SlotID: 1}},
		{15, types.RecordID{PageID: 1, SlotID: 2}},
		{3, types.RecordID{PageID: 1, SlotID: 3}},
		{7, types.RecordID{PageID: 1, SlotID: 4}},
	}

	for _, tc := range testCases {
		err := bt.Insert(types.NewIntValue(tc.key), tc.rid)
		if err != nil {
			t.Fatalf("failed to insert key %d: %v", tc.key, err)
		}
	}

	// Search for each key
	for _, tc := range testCases {
		rid, err := bt.Search(types.NewIntValue(tc.key))
		if err != nil {
			t.Errorf("failed to find key %d: %v", tc.key, err)
			continue
		}
		if rid != tc.rid {
			t.Errorf("key %d: expected RID %v, got %v", tc.key, tc.rid, rid)
		}
	}
}

func TestBTreeSearchNotFound(t *testing.T) {
	bt, cleanup := setupTestBTree(t)
	defer cleanup()

	bt.Insert(types.NewIntValue(10), types.RecordID{PageID: 1, SlotID: 0})

	_, err := bt.Search(types.NewIntValue(999))
	if err != ErrKeyNotFound {
		t.Errorf("expected ErrKeyNotFound, got %v", err)
	}
}

func TestBTreeDuplicateKey(t *testing.T) {
	bt, cleanup := setupTestBTree(t)
	defer cleanup()

	err := bt.Insert(types.NewIntValue(10), types.RecordID{PageID: 1, SlotID: 0})
	if err != nil {
		t.Fatalf("first insert failed: %v", err)
	}

	err = bt.Insert(types.NewIntValue(10), types.RecordID{PageID: 1, SlotID: 1})
	if err != ErrDuplicateKey {
		t.Errorf("expected ErrDuplicateKey, got %v", err)
	}
}

func TestBTreeManyInserts(t *testing.T) {
	bt, cleanup := setupTestBTree(t)
	defer cleanup()

	// Insert enough keys to cause splits
	n := 500
	for i := 0; i < n; i++ {
		key := int64(i)
		rid := types.RecordID{PageID: types.PageID(i / 10), SlotID: types.SlotID(i % 10)}
		err := bt.Insert(types.NewIntValue(key), rid)
		if err != nil {
			t.Fatalf("failed to insert key %d: %v", key, err)
		}
	}

	// Verify all keys can be found
	for i := 0; i < n; i++ {
		key := int64(i)
		rid, err := bt.Search(types.NewIntValue(key))
		if err != nil {
			t.Errorf("failed to find key %d: %v", key, err)
			continue
		}
		expectedRID := types.RecordID{PageID: types.PageID(i / 10), SlotID: types.SlotID(i % 10)}
		if rid != expectedRID {
			t.Errorf("key %d: expected RID %v, got %v", key, expectedRID, rid)
		}
	}
}

func TestBTreeRangeSearch(t *testing.T) {
	bt, cleanup := setupTestBTree(t)
	defer cleanup()

	// Insert sequential keys
	for i := 0; i < 100; i++ {
		bt.Insert(types.NewIntValue(int64(i)), types.RecordID{PageID: 1, SlotID: types.SlotID(i)})
	}

	// Range search [20, 30]
	results, err := bt.RangeSearch(types.NewIntValue(20), types.NewIntValue(30))
	if err != nil {
		t.Fatalf("range search failed: %v", err)
	}

	if len(results) != 11 {
		t.Errorf("expected 11 results (20-30 inclusive), got %d", len(results))
	}

	// Verify results are in order
	for i, rid := range results {
		expectedSlot := types.SlotID(20 + i)
		if rid.SlotID != expectedSlot {
			t.Errorf("result %d: expected slot %d, got %d", i, expectedSlot, rid.SlotID)
		}
	}
}

func TestBTreeDelete(t *testing.T) {
	bt, cleanup := setupTestBTree(t)
	defer cleanup()

	// Insert keys
	for i := 0; i < 50; i++ {
		bt.Insert(types.NewIntValue(int64(i)), types.RecordID{PageID: 1, SlotID: types.SlotID(i)})
	}

	// Delete some keys
	keysToDelete := []int64{10, 20, 30, 40}
	for _, key := range keysToDelete {
		err := bt.Delete(types.NewIntValue(key))
		if err != nil {
			t.Errorf("failed to delete key %d: %v", key, err)
		}
	}

	// Verify deleted keys are not found
	for _, key := range keysToDelete {
		_, err := bt.Search(types.NewIntValue(key))
		if err != ErrKeyNotFound {
			t.Errorf("key %d should have been deleted", key)
		}
	}

	// Verify other keys still exist
	for i := 0; i < 50; i++ {
		key := int64(i)
		deleted := false
		for _, dk := range keysToDelete {
			if dk == key {
				deleted = true
				break
			}
		}
		if deleted {
			continue
		}

		_, err := bt.Search(types.NewIntValue(key))
		if err != nil {
			t.Errorf("key %d should still exist: %v", key, err)
		}
	}
}

func TestBTreeScanAll(t *testing.T) {
	bt, cleanup := setupTestBTree(t)
	defer cleanup()

	// Insert keys in random order
	keys := []int64{50, 25, 75, 10, 30, 60, 90, 5, 15}
	for _, k := range keys {
		bt.Insert(types.NewIntValue(k), types.RecordID{PageID: 1, SlotID: types.SlotID(k)})
	}

	// Scan all - should be in sorted order
	resultKeys, _, err := bt.ScanAll()
	if err != nil {
		t.Fatalf("scan all failed: %v", err)
	}

	if len(resultKeys) != len(keys) {
		t.Errorf("expected %d keys, got %d", len(keys), len(resultKeys))
	}

	// Verify sorted order
	for i := 1; i < len(resultKeys); i++ {
		if resultKeys[i].Compare(resultKeys[i-1]) < 0 {
			t.Errorf("keys not in sorted order at index %d", i)
		}
	}
}

func TestBTreeStringKeys(t *testing.T) {
	tmpFile := "test_btree_str.db"
	defer os.Remove(tmpFile)

	dm, _ := disk.NewDiskManager(tmpFile)
	defer dm.Close()

	bp := buffer.NewBufferPool(100, dm)
	defer bp.FlushAllPages()

	bt, err := NewBTree("str_idx", types.TypeString, bp)
	if err != nil {
		t.Fatalf("failed to create B+ tree: %v", err)
	}

	// Insert string keys
	strings := []string{"banana", "apple", "cherry", "date", "elderberry"}
	for i, s := range strings {
		err := bt.Insert(types.NewStringValue(s), types.RecordID{PageID: 1, SlotID: types.SlotID(i)})
		if err != nil {
			t.Fatalf("failed to insert %q: %v", s, err)
		}
	}

	// Search for each string
	for i, s := range strings {
		rid, err := bt.Search(types.NewStringValue(s))
		if err != nil {
			t.Errorf("failed to find %q: %v", s, err)
			continue
		}
		if rid.SlotID != types.SlotID(i) {
			t.Errorf("%q: expected slot %d, got %d", s, i, rid.SlotID)
		}
	}

	// Verify sorted order in scan
	keys, _, _ := bt.ScanAll()
	expectedOrder := []string{"apple", "banana", "cherry", "date", "elderberry"}
	for i, k := range keys {
		if k.StrVal != expectedOrder[i] {
			t.Errorf("position %d: expected %q, got %q", i, expectedOrder[i], k.StrVal)
		}
	}
}
