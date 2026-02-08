// Package wal implements Write-Ahead Logging for durability and recovery.
// WAL ensures that all changes are logged before being applied to data pages,
// enabling crash recovery and maintaining ACID properties.
package wal

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
	"sync"

	"github.com/microdb/microdb-go/internal/types"
)

const (
	// LogRecordHeaderSize is the size of the log record header.
	// LSN(8) + PrevLSN(8) + TxnID(8) + Type(1) + PageID(4) + SlotID(2) + BeforeLen(2) + AfterLen(2) = 35
	LogRecordHeaderSize = 35

	// MaxLogRecordSize is the maximum size of a log record.
	MaxLogRecordSize = 4096
)

// LogRecordType identifies the type of log record.
type LogRecordType uint8

const (
	LogBegin LogRecordType = iota
	LogCommit
	LogAbort
	LogInsert
	LogDelete
	LogUpdate
	LogCheckpoint
)

var (
	ErrLogFull      = errors.New("log file is full")
	ErrInvalidLSN   = errors.New("invalid LSN")
	ErrCorruptedLog = errors.New("corrupted log record")
)

// LogRecord represents a single log record.
type LogRecord struct {
	LSN       types.LSN
	PrevLSN   types.LSN
	TxnID     types.TransactionID
	Type      LogRecordType
	PageID    types.PageID
	SlotID    types.SlotID
	BeforeImg []byte // For UNDO
	AfterImg  []byte // For REDO
}

// WALManager manages the write-ahead log.
type WALManager struct {
	mu           sync.Mutex
	logFile      *os.File
	logPath      string
	currentLSN   types.LSN
	flushedLSN   types.LSN
	buffer       []byte
	bufferOffset int
	bufferSize   int
	activeTxns   map[types.TransactionID]types.LSN // TxnID -> last LSN
}

// NewWALManager creates a new WAL manager.
func NewWALManager(logPath string, bufferSize int) (*WALManager, error) {
	file, err := os.OpenFile(logPath, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return nil, err
	}

	wm := &WALManager{
		logFile:    file,
		logPath:    logPath,
		currentLSN: 1,
		flushedLSN: 0,
		buffer:     make([]byte, bufferSize),
		bufferSize: bufferSize,
		activeTxns: make(map[types.TransactionID]types.LSN),
	}

	// Recover LSN from existing log
	stat, err := file.Stat()
	if err == nil && stat.Size() > 0 {
		wm.currentLSN = types.LSN(stat.Size()/LogRecordHeaderSize) + 1
	}

	return wm, nil
}

// Close closes the WAL manager.
func (wm *WALManager) Close() error {
	wm.mu.Lock()
	defer wm.mu.Unlock()

	if err := wm.flushBuffer(); err != nil {
		return err
	}

	return wm.logFile.Close()
}

// AppendLog appends a log record and returns its LSN.
func (wm *WALManager) AppendLog(record *LogRecord) (types.LSN, error) {
	wm.mu.Lock()
	defer wm.mu.Unlock()

	record.LSN = wm.currentLSN
	wm.currentLSN++

	// Get previous LSN for this transaction
	if prevLSN, ok := wm.activeTxns[record.TxnID]; ok {
		record.PrevLSN = prevLSN
	} else {
		record.PrevLSN = types.InvalidLSN
	}
	wm.activeTxns[record.TxnID] = record.LSN

	// Serialize record
	data := wm.serializeRecord(record)

	// Append to buffer
	if wm.bufferOffset+len(data) > wm.bufferSize {
		if err := wm.flushBuffer(); err != nil {
			return types.InvalidLSN, err
		}
	}

	copy(wm.buffer[wm.bufferOffset:], data)
	wm.bufferOffset += len(data)

	return record.LSN, nil
}

// LogBeginTxn logs a transaction begin.
func (wm *WALManager) LogBeginTxn(txnID types.TransactionID) (types.LSN, error) {
	return wm.AppendLog(&LogRecord{
		TxnID: txnID,
		Type:  LogBegin,
	})
}

// LogCommitTxn logs a transaction commit.
func (wm *WALManager) LogCommitTxn(txnID types.TransactionID) (types.LSN, error) {
	lsn, err := wm.AppendLog(&LogRecord{
		TxnID: txnID,
		Type:  LogCommit,
	})
	if err != nil {
		return types.InvalidLSN, err
	}

	// Force flush on commit for durability
	wm.mu.Lock()
	err = wm.flushBuffer()
	wm.mu.Unlock()

	if err != nil {
		return types.InvalidLSN, err
	}

	// Remove from active transactions
	wm.mu.Lock()
	delete(wm.activeTxns, txnID)
	wm.mu.Unlock()

	return lsn, nil
}

// LogAbortTxn logs a transaction abort.
func (wm *WALManager) LogAbortTxn(txnID types.TransactionID) (types.LSN, error) {
	lsn, err := wm.AppendLog(&LogRecord{
		TxnID: txnID,
		Type:  LogAbort,
	})
	if err != nil {
		return types.InvalidLSN, err
	}

	// Remove from active transactions
	wm.mu.Lock()
	delete(wm.activeTxns, txnID)
	wm.mu.Unlock()

	return lsn, nil
}

// LogInsert logs an insert operation.
func (wm *WALManager) LogInsert(txnID types.TransactionID, pageID types.PageID, slotID types.SlotID, afterImg []byte) (types.LSN, error) {
	return wm.AppendLog(&LogRecord{
		TxnID:    txnID,
		Type:     LogInsert,
		PageID:   pageID,
		SlotID:   slotID,
		AfterImg: afterImg,
	})
}

// LogDelete logs a delete operation.
func (wm *WALManager) LogDelete(txnID types.TransactionID, pageID types.PageID, slotID types.SlotID, beforeImg []byte) (types.LSN, error) {
	return wm.AppendLog(&LogRecord{
		TxnID:     txnID,
		Type:      LogDelete,
		PageID:    pageID,
		SlotID:    slotID,
		BeforeImg: beforeImg,
	})
}

// LogUpdate logs an update operation.
func (wm *WALManager) LogUpdate(txnID types.TransactionID, pageID types.PageID, slotID types.SlotID, beforeImg, afterImg []byte) (types.LSN, error) {
	return wm.AppendLog(&LogRecord{
		TxnID:     txnID,
		Type:      LogUpdate,
		PageID:    pageID,
		SlotID:    slotID,
		BeforeImg: beforeImg,
		AfterImg:  afterImg,
	})
}

// LogCheckpoint logs a checkpoint.
func (wm *WALManager) LogCheckpoint() (types.LSN, error) {
	lsn, err := wm.AppendLog(&LogRecord{
		Type: LogCheckpoint,
	})
	if err != nil {
		return types.InvalidLSN, err
	}

	wm.mu.Lock()
	err = wm.flushBuffer()
	wm.mu.Unlock()

	return lsn, err
}

// Flush flushes the log buffer to disk.
func (wm *WALManager) Flush() error {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	return wm.flushBuffer()
}

// flushBuffer writes the buffer to disk.
func (wm *WALManager) flushBuffer() error {
	if wm.bufferOffset == 0 {
		return nil
	}

	_, err := wm.logFile.Write(wm.buffer[:wm.bufferOffset])
	if err != nil {
		return err
	}

	err = wm.logFile.Sync()
	if err != nil {
		return err
	}

	wm.flushedLSN = wm.currentLSN - 1
	wm.bufferOffset = 0

	return nil
}

// GetFlushedLSN returns the last flushed LSN.
func (wm *WALManager) GetFlushedLSN() types.LSN {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	return wm.flushedLSN
}

// GetCurrentLSN returns the current LSN.
func (wm *WALManager) GetCurrentLSN() types.LSN {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	return wm.currentLSN
}

// serializeRecord serializes a log record to bytes.
func (wm *WALManager) serializeRecord(record *LogRecord) []byte {
	// Calculate total size
	size := LogRecordHeaderSize + len(record.BeforeImg) + len(record.AfterImg)
	data := make([]byte, size)

	offset := 0

	// LSN (8 bytes)
	binary.LittleEndian.PutUint64(data[offset:], uint64(record.LSN))
	offset += 8

	// PrevLSN (8 bytes)
	binary.LittleEndian.PutUint64(data[offset:], uint64(record.PrevLSN))
	offset += 8

	// TxnID (8 bytes)
	binary.LittleEndian.PutUint64(data[offset:], uint64(record.TxnID))
	offset += 8

	// Type (1 byte)
	data[offset] = byte(record.Type)
	offset++

	// PageID (4 bytes)
	binary.LittleEndian.PutUint32(data[offset:], uint32(record.PageID))
	offset += 4

	// SlotID (2 bytes)
	binary.LittleEndian.PutUint16(data[offset:], uint16(record.SlotID))
	offset += 2

	// BeforeImg length (2 bytes) + data
	binary.LittleEndian.PutUint16(data[offset:], uint16(len(record.BeforeImg)))
	offset += 2
	copy(data[offset:], record.BeforeImg)
	offset += len(record.BeforeImg)

	// AfterImg length (2 bytes) + data
	binary.LittleEndian.PutUint16(data[offset:], uint16(len(record.AfterImg)))
	offset += 2
	copy(data[offset:], record.AfterImg)

	return data
}

// deserializeRecord deserializes a log record from bytes.
func deserializeRecord(data []byte) (*LogRecord, error) {
	if len(data) < LogRecordHeaderSize {
		return nil, ErrCorruptedLog
	}

	record := &LogRecord{}
	offset := 0

	record.LSN = types.LSN(binary.LittleEndian.Uint64(data[offset:]))
	offset += 8

	record.PrevLSN = types.LSN(binary.LittleEndian.Uint64(data[offset:]))
	offset += 8

	record.TxnID = types.TransactionID(binary.LittleEndian.Uint64(data[offset:]))
	offset += 8

	record.Type = LogRecordType(data[offset])
	offset++

	record.PageID = types.PageID(binary.LittleEndian.Uint32(data[offset:]))
	offset += 4

	record.SlotID = types.SlotID(binary.LittleEndian.Uint16(data[offset:]))
	offset += 2

	beforeLen := binary.LittleEndian.Uint16(data[offset:])
	offset += 2
	if beforeLen > 0 {
		record.BeforeImg = make([]byte, beforeLen)
		copy(record.BeforeImg, data[offset:offset+int(beforeLen)])
		offset += int(beforeLen)
	}

	afterLen := binary.LittleEndian.Uint16(data[offset:])
	offset += 2
	if afterLen > 0 {
		record.AfterImg = make([]byte, afterLen)
		copy(record.AfterImg, data[offset:offset+int(afterLen)])
	}

	return record, nil
}

// RecoveryManager handles crash recovery using the WAL.
type RecoveryManager struct {
	walManager *WALManager
	logPath    string
}

// NewRecoveryManager creates a new recovery manager.
func NewRecoveryManager(walManager *WALManager) *RecoveryManager {
	return &RecoveryManager{
		walManager: walManager,
		logPath:    walManager.logPath,
	}
}

// Recover performs crash recovery using ARIES-style recovery.
// Phase 1: Analysis - scan log to determine winners and losers
// Phase 2: Redo - redo all logged actions
// Phase 3: Undo - undo actions of uncommitted transactions
func (rm *RecoveryManager) Recover() (*RecoveryResult, error) {
	result := &RecoveryResult{
		RedoRecords: 0,
		UndoRecords: 0,
	}

	// Read all log records
	records, err := rm.readAllRecords()
	if err != nil {
		return nil, err
	}

	if len(records) == 0 {
		return result, nil
	}

	// Phase 1: Analysis
	committedTxns := make(map[types.TransactionID]bool)
	activeTxns := make(map[types.TransactionID]bool)

	for _, record := range records {
		switch record.Type {
		case LogBegin:
			activeTxns[record.TxnID] = true
		case LogCommit:
			delete(activeTxns, record.TxnID)
			committedTxns[record.TxnID] = true
		case LogAbort:
			delete(activeTxns, record.TxnID)
		}
	}

	// Phase 2: Redo (all records from committed transactions)
	for _, record := range records {
		if committedTxns[record.TxnID] {
			result.RedoRecords++
			// In a real implementation, we would redo the operation
			result.RedoOperations = append(result.RedoOperations, record)
		}
	}

	// Phase 3: Undo (uncommitted transactions, in reverse order)
	for i := len(records) - 1; i >= 0; i-- {
		record := records[i]
		if activeTxns[record.TxnID] {
			result.UndoRecords++
			// In a real implementation, we would undo the operation
			result.UndoOperations = append(result.UndoOperations, record)
		}
	}

	result.CommittedTxns = len(committedTxns)
	result.AbortedTxns = len(activeTxns)

	return result, nil
}

// RecoveryResult contains the results of crash recovery.
type RecoveryResult struct {
	RedoRecords    int
	UndoRecords    int
	CommittedTxns  int
	AbortedTxns    int
	RedoOperations []*LogRecord
	UndoOperations []*LogRecord
}

// readAllRecords reads all log records from the log file.
func (rm *RecoveryManager) readAllRecords() ([]*LogRecord, error) {
	file, err := os.Open(rm.logPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var records []*LogRecord
	buf := make([]byte, MaxLogRecordSize)

	for {
		// Read header first (includes length fields but not the image data)
		n, err := file.Read(buf[:LogRecordHeaderSize])
		if err == io.EOF || n == 0 {
			break
		}
		if err != nil {
			return nil, err
		}
		if n < LogRecordHeaderSize {
			break // Incomplete header
		}

		// Read before/after image lengths to get full record size
		// Offsets: LSN(8) + PrevLSN(8) + TxnID(8) + Type(1) + PageID(4) + SlotID(2) = 31
		beforeLen := binary.LittleEndian.Uint16(buf[31:33])
		afterLen := binary.LittleEndian.Uint16(buf[33:35])

		totalLen := LogRecordHeaderSize + int(beforeLen) + int(afterLen)
		if int(beforeLen)+int(afterLen) > 0 {
			// Read the rest of the record (image data)
			_, err = file.Read(buf[LogRecordHeaderSize:totalLen])
			if err != nil && err != io.EOF {
				return nil, err
			}
		}

		record, err := deserializeRecord(buf[:totalLen])
		if err != nil {
			break // Corrupted record, stop reading
		}

		records = append(records, record)
	}

	return records, nil
}

// GetActiveTxns returns the list of active transactions.
func (wm *WALManager) GetActiveTxns() []types.TransactionID {
	wm.mu.Lock()
	defer wm.mu.Unlock()

	txns := make([]types.TransactionID, 0, len(wm.activeTxns))
	for txnID := range wm.activeTxns {
		txns = append(txns, txnID)
	}
	return txns
}
