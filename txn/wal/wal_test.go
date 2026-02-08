package wal

import (
	"os"
	"testing"

	"github.com/microdb/microdb-go/internal/types"
)

func setupTestWAL(t *testing.T) (*WALManager, func()) {
	tmpFile, err := os.CreateTemp("", "wal-test-*.log")
	if err != nil {
		t.Fatalf("failed to create temp file: %v", err)
	}
	tmpFile.Close()

	wm, err := NewWALManager(tmpFile.Name(), 4096)
	if err != nil {
		os.Remove(tmpFile.Name())
		t.Fatalf("failed to create WAL manager: %v", err)
	}

	cleanup := func() {
		wm.Close()
		os.Remove(tmpFile.Name())
	}

	return wm, cleanup
}

func TestWALBasicOperations(t *testing.T) {
	wm, cleanup := setupTestWAL(t)
	defer cleanup()

	txnID := types.TransactionID(1)

	// Log begin
	lsn1, err := wm.LogBeginTxn(txnID)
	if err != nil {
		t.Fatalf("LogBeginTxn failed: %v", err)
	}
	if lsn1 == types.InvalidLSN {
		t.Error("expected valid LSN for begin")
	}

	// Log insert
	lsn2, err := wm.LogInsert(txnID, 1, 0, []byte("test data"))
	if err != nil {
		t.Fatalf("LogInsert failed: %v", err)
	}
	if lsn2 <= lsn1 {
		t.Errorf("LSN should increase: %d > %d", lsn2, lsn1)
	}

	// Log commit
	lsn3, err := wm.LogCommitTxn(txnID)
	if err != nil {
		t.Fatalf("LogCommitTxn failed: %v", err)
	}
	if lsn3 <= lsn2 {
		t.Errorf("LSN should increase: %d > %d", lsn3, lsn2)
	}
}

func TestWALMultipleTransactions(t *testing.T) {
	wm, cleanup := setupTestWAL(t)
	defer cleanup()

	txn1 := types.TransactionID(1)
	txn2 := types.TransactionID(2)

	// Interleaved transactions
	wm.LogBeginTxn(txn1)
	wm.LogBeginTxn(txn2)
	wm.LogInsert(txn1, 1, 0, []byte("txn1 data"))
	wm.LogInsert(txn2, 1, 1, []byte("txn2 data"))
	wm.LogCommitTxn(txn1)
	wm.LogAbortTxn(txn2)

	// Check active transactions
	active := wm.GetActiveTxns()
	if len(active) != 0 {
		t.Errorf("expected no active transactions, got %d", len(active))
	}
}

func TestWALUpdate(t *testing.T) {
	wm, cleanup := setupTestWAL(t)
	defer cleanup()

	txnID := types.TransactionID(1)
	wm.LogBeginTxn(txnID)

	beforeImg := []byte("old value")
	afterImg := []byte("new value")

	lsn, err := wm.LogUpdate(txnID, 1, 0, beforeImg, afterImg)
	if err != nil {
		t.Fatalf("LogUpdate failed: %v", err)
	}
	if lsn == types.InvalidLSN {
		t.Error("expected valid LSN")
	}

	wm.LogCommitTxn(txnID)
}

func TestWALDelete(t *testing.T) {
	wm, cleanup := setupTestWAL(t)
	defer cleanup()

	txnID := types.TransactionID(1)
	wm.LogBeginTxn(txnID)

	beforeImg := []byte("deleted data")
	lsn, err := wm.LogDelete(txnID, 1, 0, beforeImg)
	if err != nil {
		t.Fatalf("LogDelete failed: %v", err)
	}
	if lsn == types.InvalidLSN {
		t.Error("expected valid LSN")
	}

	wm.LogCommitTxn(txnID)
}

func TestWALCheckpoint(t *testing.T) {
	wm, cleanup := setupTestWAL(t)
	defer cleanup()

	lsn, err := wm.LogCheckpoint()
	if err != nil {
		t.Fatalf("LogCheckpoint failed: %v", err)
	}
	if lsn == types.InvalidLSN {
		t.Error("expected valid LSN for checkpoint")
	}

	// Verify flush happened
	flushedLSN := wm.GetFlushedLSN()
	if flushedLSN < lsn {
		t.Errorf("flushed LSN (%d) should be >= checkpoint LSN (%d)", flushedLSN, lsn)
	}
}

func TestWALFlush(t *testing.T) {
	wm, cleanup := setupTestWAL(t)
	defer cleanup()

	txnID := types.TransactionID(1)
	wm.LogBeginTxn(txnID)
	wm.LogInsert(txnID, 1, 0, []byte("data"))

	// Flush without commit
	err := wm.Flush()
	if err != nil {
		t.Fatalf("Flush failed: %v", err)
	}

	// Should still have active transaction
	active := wm.GetActiveTxns()
	if len(active) != 1 || active[0] != txnID {
		t.Errorf("expected txn %d in active list", txnID)
	}
}

func TestWALLSNProgression(t *testing.T) {
	wm, cleanup := setupTestWAL(t)
	defer cleanup()

	var lastLSN types.LSN = 0

	for i := 0; i < 10; i++ {
		txnID := types.TransactionID(i + 1)
		lsn, _ := wm.LogBeginTxn(txnID)
		if lsn <= lastLSN {
			t.Errorf("LSN should always increase: %d <= %d", lsn, lastLSN)
		}
		lastLSN = lsn

		lsn, _ = wm.LogCommitTxn(txnID)
		if lsn <= lastLSN {
			t.Errorf("LSN should always increase: %d <= %d", lsn, lastLSN)
		}
		lastLSN = lsn
	}

	currentLSN := wm.GetCurrentLSN()
	if currentLSN <= lastLSN {
		t.Errorf("current LSN (%d) should be > last LSN (%d)", currentLSN, lastLSN)
	}
}

func TestRecoveryManager(t *testing.T) {
	tmpFile, _ := os.CreateTemp("", "recovery-test-*.log")
	tmpFile.Close()
	defer os.Remove(tmpFile.Name())

	// Create WAL with some transactions
	wm, _ := NewWALManager(tmpFile.Name(), 4096)

	// Committed transaction
	txn1 := types.TransactionID(1)
	wm.LogBeginTxn(txn1)
	wm.LogInsert(txn1, 1, 0, []byte("committed data"))
	wm.LogCommitTxn(txn1)

	// Uncommitted transaction (simulating crash)
	txn2 := types.TransactionID(2)
	wm.LogBeginTxn(txn2)
	wm.LogInsert(txn2, 1, 1, []byte("uncommitted data"))
	wm.Flush() // Flush but don't commit

	wm.Close()

	// Open new WAL and recover
	wm2, _ := NewWALManager(tmpFile.Name(), 4096)
	defer wm2.Close()

	rm := NewRecoveryManager(wm2)
	result, err := rm.Recover()
	if err != nil {
		t.Fatalf("Recovery failed: %v", err)
	}

	if result.CommittedTxns != 1 {
		t.Errorf("expected 1 committed transaction, got %d", result.CommittedTxns)
	}

	if result.AbortedTxns != 1 {
		t.Errorf("expected 1 aborted transaction, got %d", result.AbortedTxns)
	}
}

func TestRecordSerialization(t *testing.T) {
	record := &LogRecord{
		LSN:       100,
		PrevLSN:   50,
		TxnID:     types.TransactionID(42),
		Type:      LogUpdate,
		PageID:    5,
		SlotID:    3,
		BeforeImg: []byte("before"),
		AfterImg:  []byte("after"),
	}

	wm := &WALManager{}
	data := wm.serializeRecord(record)

	recovered, err := deserializeRecord(data)
	if err != nil {
		t.Fatalf("deserialize failed: %v", err)
	}

	if recovered.LSN != record.LSN {
		t.Errorf("LSN mismatch: %d != %d", recovered.LSN, record.LSN)
	}
	if recovered.PrevLSN != record.PrevLSN {
		t.Errorf("PrevLSN mismatch: %d != %d", recovered.PrevLSN, record.PrevLSN)
	}
	if recovered.TxnID != record.TxnID {
		t.Errorf("TxnID mismatch: %d != %d", recovered.TxnID, record.TxnID)
	}
	if recovered.Type != record.Type {
		t.Errorf("Type mismatch: %d != %d", recovered.Type, record.Type)
	}
	if recovered.PageID != record.PageID {
		t.Errorf("PageID mismatch: %d != %d", recovered.PageID, record.PageID)
	}
	if recovered.SlotID != record.SlotID {
		t.Errorf("SlotID mismatch: %d != %d", recovered.SlotID, record.SlotID)
	}
	if string(recovered.BeforeImg) != string(record.BeforeImg) {
		t.Errorf("BeforeImg mismatch")
	}
	if string(recovered.AfterImg) != string(record.AfterImg) {
		t.Errorf("AfterImg mismatch")
	}
}
