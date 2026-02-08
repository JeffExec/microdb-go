// Package disk manages reading and writing pages to/from disk.
package disk

import (
	"errors"
	"os"
	"sync"

	"github.com/microdb/microdb-go/internal/types"
	"github.com/microdb/microdb-go/storage/page"
)

var (
	ErrFileNotOpen = errors.New("file not open")
	ErrReadFailed  = errors.New("failed to read page")
	ErrWriteFailed = errors.New("failed to write page")
)

// DiskManager handles reading and writing pages to disk.
type DiskManager struct {
	mu           sync.Mutex
	file         *os.File
	filePath     string
	nextPageID   types.PageID
	numWrites    int64
	numReads     int64
	numFlushes   int64
}

// NewDiskManager creates a new DiskManager.
func NewDiskManager(filePath string) (*DiskManager, error) {
	// Open file with read/write, create if not exists
	file, err := os.OpenFile(filePath, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return nil, err
	}

	dm := &DiskManager{
		file:     file,
		filePath: filePath,
	}

	// Determine next page ID based on file size
	stat, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	dm.nextPageID = types.PageID(stat.Size()/page.PageSize) + 1
	if dm.nextPageID == 1 {
		dm.nextPageID = 1 // Page IDs start at 1 (0 is invalid)
	}

	return dm, nil
}

// Close closes the disk manager.
func (dm *DiskManager) Close() error {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	if dm.file != nil {
		err := dm.file.Close()
		dm.file = nil
		return err
	}
	return nil
}

// AllocatePage allocates a new page and returns its ID.
func (dm *DiskManager) AllocatePage() types.PageID {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	pageID := dm.nextPageID
	dm.nextPageID++
	return pageID
}

// DeallocatePage marks a page as free (for reuse).
// In a full implementation, this would maintain a free list.
func (dm *DiskManager) DeallocatePage(pageID types.PageID) {
	// TODO: Implement free list for page reuse
}

// ReadPage reads a page from disk.
func (dm *DiskManager) ReadPage(pageID types.PageID) ([]byte, error) {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	if dm.file == nil {
		return nil, ErrFileNotOpen
	}

	offset := int64(pageID-1) * page.PageSize
	data := make([]byte, page.PageSize)

	n, err := dm.file.ReadAt(data, offset)
	if err != nil {
		// If we're reading beyond file, return zeros (new page)
		if n == 0 {
			return data, nil
		}
		return nil, ErrReadFailed
	}

	dm.numReads++
	return data, nil
}

// WritePage writes a page to disk.
func (dm *DiskManager) WritePage(pageID types.PageID, data []byte) error {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	if dm.file == nil {
		return ErrFileNotOpen
	}

	if len(data) != page.PageSize {
		return ErrWriteFailed
	}

	offset := int64(pageID-1) * page.PageSize
	n, err := dm.file.WriteAt(data, offset)
	if err != nil || n != page.PageSize {
		return ErrWriteFailed
	}

	dm.numWrites++
	return nil
}

// Flush syncs the file to disk.
func (dm *DiskManager) Flush() error {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	if dm.file == nil {
		return ErrFileNotOpen
	}

	err := dm.file.Sync()
	if err == nil {
		dm.numFlushes++
	}
	return err
}

// GetNumWrites returns the number of pages written.
func (dm *DiskManager) GetNumWrites() int64 {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	return dm.numWrites
}

// GetNumReads returns the number of pages read.
func (dm *DiskManager) GetNumReads() int64 {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	return dm.numReads
}

// GetNumFlushes returns the number of flushes.
func (dm *DiskManager) GetNumFlushes() int64 {
	dm.mu.Lock()
	defer dm.mu.Unlock()
	return dm.numFlushes
}

// GetFilePath returns the database file path.
func (dm *DiskManager) GetFilePath() string {
	return dm.filePath
}

// GetFileSize returns the current file size.
func (dm *DiskManager) GetFileSize() (int64, error) {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	if dm.file == nil {
		return 0, ErrFileNotOpen
	}

	stat, err := dm.file.Stat()
	if err != nil {
		return 0, err
	}
	return stat.Size(), nil
}
