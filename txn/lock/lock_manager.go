// Package lock implements lock management for concurrency control.
package lock

import (
	"errors"
	"sync"
	"time"

	"github.com/microdb/microdb-go/internal/types"
)

// LockMode represents the type of lock.
type LockMode int

const (
	LockShared    LockMode = iota // Read lock - multiple transactions can hold
	LockExclusive                 // Write lock - only one transaction can hold
)

var (
	ErrLockTimeout    = errors.New("lock acquisition timed out")
	ErrDeadlock       = errors.New("deadlock detected")
	ErrLockNotHeld    = errors.New("lock not held by transaction")
	ErrIncompatible   = errors.New("incompatible lock mode")
)

// LockRequest represents a pending lock request.
type LockRequest struct {
	TxnID   types.TransactionID
	Mode    LockMode
	Granted bool
	WaitCh  chan struct{}
}

// LockEntry represents all locks on a resource.
type LockEntry struct {
	mu       sync.Mutex
	holders  map[types.TransactionID]LockMode
	waiters  []*LockRequest
}

// LockManager manages locks on database resources.
type LockManager struct {
	mu        sync.RWMutex
	locks     map[string]*LockEntry // resource -> lock entry
	txnLocks  map[types.TransactionID]map[string]LockMode // txn -> resources
	waitFor   map[types.TransactionID]types.TransactionID // for deadlock detection
	timeout   time.Duration
}

// NewLockManager creates a new lock manager.
func NewLockManager(timeout time.Duration) *LockManager {
	return &LockManager{
		locks:    make(map[string]*LockEntry),
		txnLocks: make(map[types.TransactionID]map[string]LockMode),
		waitFor:  make(map[types.TransactionID]types.TransactionID),
		timeout:  timeout,
	}
}

// ResourceKey creates a resource key for a page.
func PageResourceKey(pageID types.PageID) string {
	return string(rune(pageID))
}

// ResourceKey creates a resource key for a record.
func RecordResourceKey(rid types.RecordID) string {
	return string(rune(rid.PageID)) + ":" + string(rune(rid.SlotID))
}

// TableResourceKey creates a resource key for a table.
func TableResourceKey(tableName string) string {
	return "table:" + tableName
}

// Lock acquires a lock on a resource.
func (lm *LockManager) Lock(txnID types.TransactionID, resource string, mode LockMode) error {
	lm.mu.Lock()

	// Get or create lock entry
	entry, ok := lm.locks[resource]
	if !ok {
		entry = &LockEntry{
			holders: make(map[types.TransactionID]LockMode),
		}
		lm.locks[resource] = entry
	}

	// Track locks held by transaction
	if _, ok := lm.txnLocks[txnID]; !ok {
		lm.txnLocks[txnID] = make(map[string]LockMode)
	}

	entry.mu.Lock()
	lm.mu.Unlock()

	// Check if we already hold the lock
	if currentMode, held := entry.holders[txnID]; held {
		if currentMode >= mode {
			// Already have sufficient lock
			entry.mu.Unlock()
			return nil
		}
		// Try to upgrade (shared -> exclusive)
		if mode == LockExclusive && currentMode == LockShared {
			if len(entry.holders) == 1 {
				// Only holder, can upgrade
				entry.holders[txnID] = LockExclusive
				lm.mu.Lock()
				lm.txnLocks[txnID][resource] = LockExclusive
				lm.mu.Unlock()
				entry.mu.Unlock()
				return nil
			}
			// Need to wait for others to release
		}
	}

	// Check if lock can be granted immediately
	if lm.canGrant(entry, txnID, mode) {
		entry.holders[txnID] = mode
		lm.mu.Lock()
		lm.txnLocks[txnID][resource] = mode
		lm.mu.Unlock()
		entry.mu.Unlock()
		return nil
	}

	// Need to wait
	request := &LockRequest{
		TxnID:   txnID,
		Mode:    mode,
		Granted: false,
		WaitCh:  make(chan struct{}),
	}
	entry.waiters = append(entry.waiters, request)

	// Check for deadlock before waiting
	for holderTxn := range entry.holders {
		if holderTxn != txnID {
			lm.mu.Lock()
			lm.waitFor[txnID] = holderTxn
			if lm.detectDeadlock(txnID) {
				delete(lm.waitFor, txnID)
				lm.mu.Unlock()
				// Remove from waiters
				entry.waiters = removeWaiter(entry.waiters, request)
				entry.mu.Unlock()
				return ErrDeadlock
			}
			lm.mu.Unlock()
			break
		}
	}

	entry.mu.Unlock()

	// Wait for lock with timeout
	select {
	case <-request.WaitCh:
		lm.mu.Lock()
		delete(lm.waitFor, txnID)
		lm.mu.Unlock()
		return nil
	case <-time.After(lm.timeout):
		lm.mu.Lock()
		delete(lm.waitFor, txnID)
		lm.mu.Unlock()

		entry.mu.Lock()
		entry.waiters = removeWaiter(entry.waiters, request)
		entry.mu.Unlock()
		return ErrLockTimeout
	}
}

// canGrant checks if a lock can be granted.
func (lm *LockManager) canGrant(entry *LockEntry, txnID types.TransactionID, mode LockMode) bool {
	if len(entry.holders) == 0 {
		return true
	}

	// Check for conflicting locks
	for holderTxn, holderMode := range entry.holders {
		if holderTxn == txnID {
			continue
		}

		// Shared locks are compatible with each other
		if mode == LockShared && holderMode == LockShared {
			continue
		}

		// All other combinations are incompatible
		return false
	}

	return true
}

// detectDeadlock uses DFS to detect cycles in the wait-for graph.
func (lm *LockManager) detectDeadlock(startTxn types.TransactionID) bool {
	visited := make(map[types.TransactionID]bool)
	return lm.dfsDeadlock(startTxn, startTxn, visited)
}

func (lm *LockManager) dfsDeadlock(current, target types.TransactionID, visited map[types.TransactionID]bool) bool {
	if visited[current] {
		return current == target
	}
	visited[current] = true

	if waitingFor, ok := lm.waitFor[current]; ok {
		if waitingFor == target {
			return true
		}
		return lm.dfsDeadlock(waitingFor, target, visited)
	}

	return false
}

// Unlock releases a lock on a resource.
func (lm *LockManager) Unlock(txnID types.TransactionID, resource string) error {
	lm.mu.Lock()
	entry, ok := lm.locks[resource]
	if !ok {
		lm.mu.Unlock()
		return ErrLockNotHeld
	}

	entry.mu.Lock()
	lm.mu.Unlock()

	if _, held := entry.holders[txnID]; !held {
		entry.mu.Unlock()
		return ErrLockNotHeld
	}

	// Release lock
	delete(entry.holders, txnID)

	lm.mu.Lock()
	if locks, ok := lm.txnLocks[txnID]; ok {
		delete(locks, resource)
	}
	lm.mu.Unlock()

	// Grant waiting requests
	lm.grantWaiters(entry)

	entry.mu.Unlock()
	return nil
}

// grantWaiters grants locks to waiting requests.
func (lm *LockManager) grantWaiters(entry *LockEntry) {
	var granted []*LockRequest

	for _, request := range entry.waiters {
		if lm.canGrant(entry, request.TxnID, request.Mode) {
			entry.holders[request.TxnID] = request.Mode
			request.Granted = true
			granted = append(granted, request)

			lm.mu.Lock()
			if _, ok := lm.txnLocks[request.TxnID]; !ok {
				lm.txnLocks[request.TxnID] = make(map[string]LockMode)
			}
			lm.mu.Unlock()
		}
	}

	// Remove granted requests and notify
	for _, request := range granted {
		entry.waiters = removeWaiter(entry.waiters, request)
		close(request.WaitCh)
	}
}

// UnlockAll releases all locks held by a transaction.
func (lm *LockManager) UnlockAll(txnID types.TransactionID) {
	lm.mu.Lock()
	locks, ok := lm.txnLocks[txnID]
	if !ok {
		lm.mu.Unlock()
		return
	}

	// Collect resources to unlock
	resources := make([]string, 0, len(locks))
	for resource := range locks {
		resources = append(resources, resource)
	}
	delete(lm.txnLocks, txnID)
	lm.mu.Unlock()

	// Unlock each resource
	for _, resource := range resources {
		lm.mu.RLock()
		entry, ok := lm.locks[resource]
		lm.mu.RUnlock()

		if ok {
			entry.mu.Lock()
			delete(entry.holders, txnID)
			lm.grantWaiters(entry)
			entry.mu.Unlock()
		}
	}
}

// GetLocksForTxn returns all locks held by a transaction.
func (lm *LockManager) GetLocksForTxn(txnID types.TransactionID) map[string]LockMode {
	lm.mu.RLock()
	defer lm.mu.RUnlock()

	result := make(map[string]LockMode)
	if locks, ok := lm.txnLocks[txnID]; ok {
		for k, v := range locks {
			result[k] = v
		}
	}
	return result
}

// GetLockHolders returns all transactions holding a lock on a resource.
func (lm *LockManager) GetLockHolders(resource string) map[types.TransactionID]LockMode {
	lm.mu.RLock()
	entry, ok := lm.locks[resource]
	lm.mu.RUnlock()

	if !ok {
		return nil
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()

	result := make(map[types.TransactionID]LockMode)
	for txn, mode := range entry.holders {
		result[txn] = mode
	}
	return result
}

func removeWaiter(waiters []*LockRequest, request *LockRequest) []*LockRequest {
	for i, r := range waiters {
		if r == request {
			return append(waiters[:i], waiters[i+1:]...)
		}
	}
	return waiters
}
