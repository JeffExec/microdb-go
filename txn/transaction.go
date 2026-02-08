// Package txn implements transaction management with ACID properties.
package txn

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/microdb/microdb-go/internal/types"
	"github.com/microdb/microdb-go/txn/lock"
	"github.com/microdb/microdb-go/txn/wal"
)

// TransactionState represents the state of a transaction.
type TransactionState int

const (
	TxnStateActive TransactionState = iota
	TxnStateCommitted
	TxnStateAborted
)

var (
	ErrTxnNotActive  = errors.New("transaction is not active")
	ErrTxnAborted    = errors.New("transaction was aborted")
)

// Transaction represents a database transaction.
type Transaction struct {
	ID        types.TransactionID
	State     TransactionState
	StartTime time.Time
	StartLSN  types.LSN
	mu        sync.Mutex
}

// TransactionManager manages transactions.
type TransactionManager struct {
	mu            sync.Mutex
	nextTxnID     uint64
	transactions  map[types.TransactionID]*Transaction
	walManager    *wal.WALManager
	lockManager   *lock.LockManager
}

// NewTransactionManager creates a new transaction manager.
func NewTransactionManager(walManager *wal.WALManager, lockManager *lock.LockManager) *TransactionManager {
	return &TransactionManager{
		nextTxnID:    1,
		transactions: make(map[types.TransactionID]*Transaction),
		walManager:   walManager,
		lockManager:  lockManager,
	}
}

// Begin starts a new transaction.
func (tm *TransactionManager) Begin() (*Transaction, error) {
	txnID := types.TransactionID(atomic.AddUint64(&tm.nextTxnID, 1))

	// Log transaction begin
	lsn, err := tm.walManager.LogBeginTxn(txnID)
	if err != nil {
		return nil, err
	}

	txn := &Transaction{
		ID:        txnID,
		State:     TxnStateActive,
		StartTime: time.Now(),
		StartLSN:  lsn,
	}

	tm.mu.Lock()
	tm.transactions[txnID] = txn
	tm.mu.Unlock()

	return txn, nil
}

// Commit commits a transaction.
func (tm *TransactionManager) Commit(txn *Transaction) error {
	txn.mu.Lock()
	defer txn.mu.Unlock()

	if txn.State != TxnStateActive {
		return ErrTxnNotActive
	}

	// Log commit
	_, err := tm.walManager.LogCommitTxn(txn.ID)
	if err != nil {
		return err
	}

	// Release all locks
	tm.lockManager.UnlockAll(txn.ID)

	txn.State = TxnStateCommitted

	tm.mu.Lock()
	delete(tm.transactions, txn.ID)
	tm.mu.Unlock()

	return nil
}

// Abort aborts a transaction.
func (tm *TransactionManager) Abort(txn *Transaction) error {
	txn.mu.Lock()
	defer txn.mu.Unlock()

	if txn.State != TxnStateActive {
		return ErrTxnNotActive
	}

	// Log abort
	_, err := tm.walManager.LogAbortTxn(txn.ID)
	if err != nil {
		return err
	}

	// Release all locks
	tm.lockManager.UnlockAll(txn.ID)

	txn.State = TxnStateAborted

	tm.mu.Lock()
	delete(tm.transactions, txn.ID)
	tm.mu.Unlock()

	return nil
}

// LogInsert logs an insert operation for a transaction.
func (tm *TransactionManager) LogInsert(txn *Transaction, pageID types.PageID, slotID types.SlotID, data []byte) (types.LSN, error) {
	txn.mu.Lock()
	defer txn.mu.Unlock()

	if txn.State != TxnStateActive {
		return types.InvalidLSN, ErrTxnNotActive
	}

	return tm.walManager.LogInsert(txn.ID, pageID, slotID, data)
}

// LogDelete logs a delete operation for a transaction.
func (tm *TransactionManager) LogDelete(txn *Transaction, pageID types.PageID, slotID types.SlotID, data []byte) (types.LSN, error) {
	txn.mu.Lock()
	defer txn.mu.Unlock()

	if txn.State != TxnStateActive {
		return types.InvalidLSN, ErrTxnNotActive
	}

	return tm.walManager.LogDelete(txn.ID, pageID, slotID, data)
}

// LogUpdate logs an update operation for a transaction.
func (tm *TransactionManager) LogUpdate(txn *Transaction, pageID types.PageID, slotID types.SlotID, before, after []byte) (types.LSN, error) {
	txn.mu.Lock()
	defer txn.mu.Unlock()

	if txn.State != TxnStateActive {
		return types.InvalidLSN, ErrTxnNotActive
	}

	return tm.walManager.LogUpdate(txn.ID, pageID, slotID, before, after)
}

// AcquireLock acquires a lock for a transaction.
func (tm *TransactionManager) AcquireLock(txn *Transaction, resource string, mode lock.LockMode) error {
	txn.mu.Lock()
	if txn.State != TxnStateActive {
		txn.mu.Unlock()
		return ErrTxnNotActive
	}
	txn.mu.Unlock()

	return tm.lockManager.Lock(txn.ID, resource, mode)
}

// ReleaseLock releases a specific lock for a transaction.
func (tm *TransactionManager) ReleaseLock(txn *Transaction, resource string) error {
	return tm.lockManager.Unlock(txn.ID, resource)
}

// GetTransaction returns a transaction by ID.
func (tm *TransactionManager) GetTransaction(txnID types.TransactionID) (*Transaction, bool) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	txn, ok := tm.transactions[txnID]
	return txn, ok
}

// GetActiveTransactions returns all active transactions.
func (tm *TransactionManager) GetActiveTransactions() []*Transaction {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	txns := make([]*Transaction, 0, len(tm.transactions))
	for _, txn := range tm.transactions {
		txns = append(txns, txn)
	}
	return txns
}

// Checkpoint performs a checkpoint.
func (tm *TransactionManager) Checkpoint() error {
	_, err := tm.walManager.LogCheckpoint()
	return err
}

// GetWALManager returns the WAL manager.
func (tm *TransactionManager) GetWALManager() *wal.WALManager {
	return tm.walManager
}

// GetLockManager returns the lock manager.
func (tm *TransactionManager) GetLockManager() *lock.LockManager {
	return tm.lockManager
}

// IsActive returns whether the transaction is active.
func (txn *Transaction) IsActive() bool {
	txn.mu.Lock()
	defer txn.mu.Unlock()
	return txn.State == TxnStateActive
}

// Duration returns how long the transaction has been running.
func (txn *Transaction) Duration() time.Duration {
	return time.Since(txn.StartTime)
}
