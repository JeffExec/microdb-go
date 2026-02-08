package page

import (
	"testing"

	"github.com/microdb/microdb-go/internal/types"
)

func TestNewPage(t *testing.T) {
	p := NewPage(1, PageTypeData)

	if p.GetPageID() != 1 {
		t.Errorf("expected page ID 1, got %d", p.GetPageID())
	}

	if p.GetPageType() != PageTypeData {
		t.Errorf("expected PageTypeData, got %d", p.GetPageType())
	}

	if p.GetSlotCount() != 0 {
		t.Errorf("expected 0 slots, got %d", p.GetSlotCount())
	}

	expectedFreeSpace := uint16(PageSize - HeaderSize)
	if p.GetFreeSpace() != expectedFreeSpace {
		t.Errorf("expected free space %d, got %d", expectedFreeSpace, p.GetFreeSpace())
	}
}

func TestInsertAndGetRecord(t *testing.T) {
	p := NewPage(1, PageTypeData)

	record := []byte("Hello, World!")
	slotID, err := p.InsertRecord(record)
	if err != nil {
		t.Fatalf("failed to insert record: %v", err)
	}

	if slotID != 0 {
		t.Errorf("expected slot ID 0, got %d", slotID)
	}

	retrieved, err := p.GetRecord(slotID)
	if err != nil {
		t.Fatalf("failed to get record: %v", err)
	}

	if string(retrieved) != string(record) {
		t.Errorf("expected %q, got %q", string(record), string(retrieved))
	}
}

func TestMultipleRecords(t *testing.T) {
	p := NewPage(1, PageTypeData)

	records := []string{"first", "second", "third", "fourth"}
	var slotIDs []types.SlotID

	for _, r := range records {
		slotID, err := p.InsertRecord([]byte(r))
		if err != nil {
			t.Fatalf("failed to insert record: %v", err)
		}
		slotIDs = append(slotIDs, slotID)
	}

	if p.GetSlotCount() != 4 {
		t.Errorf("expected 4 slots, got %d", p.GetSlotCount())
	}

	for i, slotID := range slotIDs {
		retrieved, err := p.GetRecord(slotID)
		if err != nil {
			t.Fatalf("failed to get record at slot %d: %v", slotID, err)
		}
		if string(retrieved) != records[i] {
			t.Errorf("slot %d: expected %q, got %q", slotID, records[i], string(retrieved))
		}
	}
}

func TestDeleteRecord(t *testing.T) {
	p := NewPage(1, PageTypeData)

	record := []byte("to be deleted")
	slotID, err := p.InsertRecord(record)
	if err != nil {
		t.Fatalf("failed to insert record: %v", err)
	}

	err = p.DeleteRecord(slotID)
	if err != nil {
		t.Fatalf("failed to delete record: %v", err)
	}

	_, err = p.GetRecord(slotID)
	if err != ErrSlotNotFound {
		t.Errorf("expected ErrSlotNotFound, got %v", err)
	}
}

func TestUpdateRecord(t *testing.T) {
	p := NewPage(1, PageTypeData)

	record := []byte("original")
	slotID, err := p.InsertRecord(record)
	if err != nil {
		t.Fatalf("failed to insert record: %v", err)
	}

	// Update with same-size record
	updated := []byte("modified")
	err = p.UpdateRecord(slotID, updated)
	if err != nil {
		t.Fatalf("failed to update record: %v", err)
	}

	retrieved, err := p.GetRecord(slotID)
	if err != nil {
		t.Fatalf("failed to get record: %v", err)
	}

	if string(retrieved) != "modified" {
		t.Errorf("expected 'modified', got %q", string(retrieved))
	}
}

func TestPageFull(t *testing.T) {
	p := NewPage(1, PageTypeData)

	// Insert large records until page is full
	largeRecord := make([]byte, 500)
	for i := range largeRecord {
		largeRecord[i] = byte('A')
	}

	count := 0
	for {
		_, err := p.InsertRecord(largeRecord)
		if err == ErrPageFull {
			break
		}
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		count++
		if count > 100 {
			t.Fatal("inserted too many records without page becoming full")
		}
	}

	if count == 0 {
		t.Error("should have been able to insert at least one record")
	}
}

func TestIterateRecords(t *testing.T) {
	p := NewPage(1, PageTypeData)

	records := []string{"a", "b", "c", "d", "e"}
	for _, r := range records {
		_, err := p.InsertRecord([]byte(r))
		if err != nil {
			t.Fatalf("failed to insert: %v", err)
		}
	}

	// Delete middle record
	p.DeleteRecord(2)

	var found []string
	p.IterateRecords(func(slotID types.SlotID, record []byte) bool {
		found = append(found, string(record))
		return true
	})

	if len(found) != 4 {
		t.Errorf("expected 4 records, got %d", len(found))
	}
}

func TestCompact(t *testing.T) {
	p := NewPage(1, PageTypeData)

	// Insert and delete to create fragmentation
	for i := 0; i < 10; i++ {
		p.InsertRecord([]byte("record"))
	}

	// Delete every other record
	for i := 0; i < 10; i += 2 {
		p.DeleteRecord(types.SlotID(i))
	}

	freeSpaceBefore := p.GetFreeSpace()

	p.Compact()

	freeSpaceAfter := p.GetFreeSpace()

	// After compaction, we should have more contiguous free space
	// (though the actual amount might be similar since we track free space in slots)
	if freeSpaceAfter < freeSpaceBefore {
		t.Errorf("compaction should not reduce free space")
	}

	// Verify remaining records are still accessible
	count := 0
	p.IterateRecords(func(slotID types.SlotID, record []byte) bool {
		count++
		return true
	})

	if count != 5 {
		t.Errorf("expected 5 records after compaction, got %d", count)
	}
}

func TestPageSerialization(t *testing.T) {
	p := NewPage(42, PageTypeIndex)

	p.InsertRecord([]byte("test data"))
	p.InsertRecord([]byte("more data"))

	// Get raw data
	data := p.GetData()

	// Create new page from data
	p2 := NewPageFromData(42, data)

	if p2.GetPageID() != 42 {
		t.Errorf("expected page ID 42, got %d", p2.GetPageID())
	}

	if p2.GetPageType() != PageTypeIndex {
		t.Errorf("expected PageTypeIndex, got %d", p2.GetPageType())
	}

	if p2.GetSlotCount() != p.GetSlotCount() {
		t.Errorf("slot count mismatch: expected %d, got %d", p.GetSlotCount(), p2.GetSlotCount())
	}

	// Verify records
	record, err := p2.GetRecord(0)
	if err != nil {
		t.Fatalf("failed to get record: %v", err)
	}

	if string(record) != "test data" {
		t.Errorf("expected 'test data', got %q", string(record))
	}
}

func TestPinCount(t *testing.T) {
	p := NewPage(1, PageTypeData)

	if p.GetPinCount() != 0 {
		t.Errorf("expected pin count 0, got %d", p.GetPinCount())
	}

	p.Pin()
	p.Pin()

	if p.GetPinCount() != 2 {
		t.Errorf("expected pin count 2, got %d", p.GetPinCount())
	}

	p.Unpin()

	if p.GetPinCount() != 1 {
		t.Errorf("expected pin count 1, got %d", p.GetPinCount())
	}

	// Unpin more than pinned
	p.Unpin()
	p.Unpin()

	if p.GetPinCount() != 0 {
		t.Errorf("expected pin count 0 (not negative), got %d", p.GetPinCount())
	}
}
