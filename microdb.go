// Package microdb implements a simple database engine from scratch.
// It provides SQL query support with ACID transactions.
package microdb

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/microdb/microdb-go/internal/types"
	"github.com/microdb/microdb-go/query/ast"
	"github.com/microdb/microdb-go/query/executor"
	"github.com/microdb/microdb-go/query/parser"
	"github.com/microdb/microdb-go/storage/buffer"
	"github.com/microdb/microdb-go/storage/disk"
	"github.com/microdb/microdb-go/txn"
	"github.com/microdb/microdb-go/txn/lock"
	"github.com/microdb/microdb-go/txn/wal"
)

const (
	DefaultBufferPoolSize = 1024
	DefaultWALBufferSize  = 65536
	DefaultLockTimeout    = 5 * time.Second
)

// Config holds database configuration.
type Config struct {
	DataDir        string
	BufferPoolSize int
	WALBufferSize  int
	LockTimeout    time.Duration
}

// DefaultConfig returns default configuration.
func DefaultConfig(dataDir string) *Config {
	return &Config{
		DataDir:        dataDir,
		BufferPoolSize: DefaultBufferPoolSize,
		WALBufferSize:  DefaultWALBufferSize,
		LockTimeout:    DefaultLockTimeout,
	}
}

// DB represents a MicroDB database instance.
type DB struct {
	mu              sync.RWMutex
	config          *Config
	diskManager     *disk.DiskManager
	bufferPool      *buffer.BufferPool
	walManager      *wal.WALManager
	lockManager     *lock.LockManager
	txnManager      *txn.TransactionManager
	executor        *executor.Executor
	closed          bool
}

// Open opens or creates a database at the specified directory.
func Open(config *Config) (*DB, error) {
	// Create data directory if it doesn't exist
	if err := os.MkdirAll(config.DataDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create data directory: %w", err)
	}

	// Initialize disk manager
	dataPath := filepath.Join(config.DataDir, "data.db")
	diskManager, err := disk.NewDiskManager(dataPath)
	if err != nil {
		return nil, fmt.Errorf("failed to create disk manager: %w", err)
	}

	// Initialize buffer pool
	bufferPool := buffer.NewBufferPool(config.BufferPoolSize, diskManager)

	// Initialize WAL
	walPath := filepath.Join(config.DataDir, "wal.log")
	walManager, err := wal.NewWALManager(walPath, config.WALBufferSize)
	if err != nil {
		diskManager.Close()
		return nil, fmt.Errorf("failed to create WAL manager: %w", err)
	}

	// Initialize lock manager
	lockManager := lock.NewLockManager(config.LockTimeout)

	// Initialize transaction manager
	txnManager := txn.NewTransactionManager(walManager, lockManager)

	// Initialize executor
	exec := executor.NewExecutor(bufferPool)

	db := &DB{
		config:      config,
		diskManager: diskManager,
		bufferPool:  bufferPool,
		walManager:  walManager,
		lockManager: lockManager,
		txnManager:  txnManager,
		executor:    exec,
	}

	// Perform recovery if needed
	if err := db.recover(); err != nil {
		db.Close()
		return nil, fmt.Errorf("recovery failed: %w", err)
	}

	return db, nil
}

// recover performs crash recovery.
func (db *DB) recover() error {
	rm := wal.NewRecoveryManager(db.walManager)
	result, err := rm.Recover()
	if err != nil {
		return err
	}

	if result.RedoRecords > 0 || result.UndoRecords > 0 {
		fmt.Printf("Recovery: Redo %d records, Undo %d records, %d committed, %d aborted\n",
			result.RedoRecords, result.UndoRecords, result.CommittedTxns, result.AbortedTxns)
	}

	return nil
}

// Close closes the database.
func (db *DB) Close() error {
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.closed {
		return nil
	}
	db.closed = true

	// Flush buffer pool
	if err := db.bufferPool.FlushAllPages(); err != nil {
		return err
	}

	// Close WAL
	if err := db.walManager.Close(); err != nil {
		return err
	}

	// Close disk manager
	if err := db.diskManager.Close(); err != nil {
		return err
	}

	return nil
}

// Execute executes a SQL query and returns the result.
func (db *DB) Execute(sql string) (*executor.QueryResult, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()

	if db.closed {
		return nil, fmt.Errorf("database is closed")
	}

	// Parse SQL
	p := parser.NewParser(sql)
	stmt, err := p.Parse()
	if err != nil {
		return nil, fmt.Errorf("parse error: %w", err)
	}

	// Execute statement
	return db.executor.Execute(stmt)
}

// ExecuteStatement executes a parsed statement.
func (db *DB) ExecuteStatement(stmt ast.Statement) (*executor.QueryResult, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()

	if db.closed {
		return nil, fmt.Errorf("database is closed")
	}

	return db.executor.Execute(stmt)
}

// BeginTransaction starts a new transaction.
func (db *DB) BeginTransaction() (*txn.Transaction, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()

	if db.closed {
		return nil, fmt.Errorf("database is closed")
	}

	return db.txnManager.Begin()
}

// Commit commits a transaction.
func (db *DB) Commit(tx *txn.Transaction) error {
	return db.txnManager.Commit(tx)
}

// Rollback rolls back a transaction.
func (db *DB) Rollback(tx *txn.Transaction) error {
	return db.txnManager.Abort(tx)
}

// Checkpoint performs a checkpoint.
func (db *DB) Checkpoint() error {
	db.mu.Lock()
	defer db.mu.Unlock()

	if db.closed {
		return fmt.Errorf("database is closed")
	}

	// Flush all dirty pages
	if err := db.bufferPool.FlushAllPages(); err != nil {
		return err
	}

	// Log checkpoint
	return db.txnManager.Checkpoint()
}

// Stats returns database statistics.
func (db *DB) Stats() *Stats {
	db.mu.RLock()
	defer db.mu.RUnlock()

	fileSize, _ := db.diskManager.GetFileSize()

	return &Stats{
		BufferPoolSize:  db.bufferPool.GetPoolSize(),
		BufferPoolHits:  db.bufferPool.GetPageHits(),
		BufferPoolMiss:  db.bufferPool.GetPageMisses(),
		HitRatio:        db.bufferPool.GetHitRatio(),
		DiskReads:       db.diskManager.GetNumReads(),
		DiskWrites:      db.diskManager.GetNumWrites(),
		DiskFlushes:     db.diskManager.GetNumFlushes(),
		WALCurrentLSN:   db.walManager.GetCurrentLSN(),
		WALFlushedLSN:   db.walManager.GetFlushedLSN(),
		ActiveTxns:      len(db.txnManager.GetActiveTransactions()),
		FileSize:        fileSize,
	}
}

// Stats holds database statistics.
type Stats struct {
	BufferPoolSize  int
	BufferPoolHits  int64
	BufferPoolMiss  int64
	HitRatio        float64
	DiskReads       int64
	DiskWrites      int64
	DiskFlushes     int64
	WALCurrentLSN   types.LSN
	WALFlushedLSN   types.LSN
	ActiveTxns      int
	FileSize        int64
}

// GetBufferPool returns the buffer pool (for advanced usage).
func (db *DB) GetBufferPool() *buffer.BufferPool {
	return db.bufferPool
}

// GetCatalog returns the catalog.
func (db *DB) GetCatalog() *executor.Catalog {
	return db.executor.GetCatalog()
}

// ListTables returns all table names.
func (db *DB) ListTables() []string {
	return db.executor.GetCatalog().ListTables()
}
