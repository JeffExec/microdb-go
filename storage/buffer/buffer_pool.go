// Package buffer implements the buffer pool manager.
// The buffer pool caches pages in memory and manages eviction.
package buffer

import (
	"container/list"
	"errors"
	"sync"

	"github.com/microdb/microdb-go/internal/types"
	"github.com/microdb/microdb-go/storage/disk"
	"github.com/microdb/microdb-go/storage/page"
)

var (
	ErrBufferPoolFull = errors.New("buffer pool is full, no pages to evict")
	ErrPageNotFound   = errors.New("page not found in buffer pool")
)

// BufferPool manages pages in memory with LRU eviction.
type BufferPool struct {
	mu          sync.Mutex
	poolSize    int
	pages       map[types.PageID]*FrameEntry
	freeList    []int
	frames      []*FrameEntry
	lruList     *list.List
	diskManager *disk.DiskManager
	pageHits    int64
	pageMisses  int64
}

// FrameEntry represents a buffer frame holding a page.
type FrameEntry struct {
	page       *page.Page
	frameID    int
	pinCount   int
	dirty      bool
	lruElement *list.Element
}

// NewBufferPool creates a new buffer pool with the given size.
func NewBufferPool(poolSize int, diskManager *disk.DiskManager) *BufferPool {
	bp := &BufferPool{
		poolSize:    poolSize,
		pages:       make(map[types.PageID]*FrameEntry),
		freeList:    make([]int, poolSize),
		frames:      make([]*FrameEntry, poolSize),
		lruList:     list.New(),
		diskManager: diskManager,
	}

	// Initialize free list
	for i := 0; i < poolSize; i++ {
		bp.freeList[i] = i
		bp.frames[i] = &FrameEntry{frameID: i}
	}

	return bp
}

// FetchPage fetches a page from the buffer pool, loading from disk if necessary.
func (bp *BufferPool) FetchPage(pageID types.PageID) (*page.Page, error) {
	bp.mu.Lock()
	defer bp.mu.Unlock()

	// Check if page is already in the pool
	if entry, ok := bp.pages[pageID]; ok {
		bp.pageHits++
		entry.pinCount++
		// Move to front of LRU
		if entry.lruElement != nil {
			bp.lruList.MoveToFront(entry.lruElement)
		}
		return entry.page, nil
	}

	bp.pageMisses++

	// Need to load page from disk
	frameID, err := bp.getFrame()
	if err != nil {
		return nil, err
	}

	// Read page from disk
	data, err := bp.diskManager.ReadPage(pageID)
	if err != nil {
		return nil, err
	}

	// Create page from data
	pg := page.NewPageFromData(pageID, data)

	// Set up frame entry
	entry := bp.frames[frameID]
	entry.page = pg
	entry.pinCount = 1
	entry.dirty = false
	entry.lruElement = bp.lruList.PushFront(pageID)

	bp.pages[pageID] = entry

	return pg, nil
}

// NewPage creates a new page in the buffer pool.
func (bp *BufferPool) NewPage(pageType page.PageType) (*page.Page, error) {
	bp.mu.Lock()
	defer bp.mu.Unlock()

	frameID, err := bp.getFrame()
	if err != nil {
		return nil, err
	}

	// Allocate new page ID
	pageID := bp.diskManager.AllocatePage()

	// Create new page
	pg := page.NewPage(pageID, pageType)

	// Set up frame entry
	entry := bp.frames[frameID]
	entry.page = pg
	entry.pinCount = 1
	entry.dirty = true
	entry.lruElement = bp.lruList.PushFront(pageID)

	bp.pages[pageID] = entry

	return pg, nil
}

// getFrame returns a frame ID, evicting if necessary.
func (bp *BufferPool) getFrame() (int, error) {
	// Try to get from free list
	if len(bp.freeList) > 0 {
		frameID := bp.freeList[len(bp.freeList)-1]
		bp.freeList = bp.freeList[:len(bp.freeList)-1]
		return frameID, nil
	}

	// Need to evict a page (LRU)
	return bp.evictPage()
}

// evictPage evicts the least recently used unpinned page.
func (bp *BufferPool) evictPage() (int, error) {
	// Walk LRU list from back (least recently used)
	for e := bp.lruList.Back(); e != nil; e = e.Prev() {
		pageID := e.Value.(types.PageID)
		entry := bp.pages[pageID]

		if entry.pinCount == 0 {
			// Found a page to evict
			// Flush if dirty
			if entry.dirty {
				if err := bp.flushPage(entry); err != nil {
					return 0, err
				}
			}

			// Remove from LRU and page map
			bp.lruList.Remove(e)
			delete(bp.pages, pageID)

			return entry.frameID, nil
		}
	}

	return 0, ErrBufferPoolFull
}

// flushPage writes a page to disk.
func (bp *BufferPool) flushPage(entry *FrameEntry) error {
	if !entry.dirty || entry.page == nil {
		return nil
	}

	err := bp.diskManager.WritePage(entry.page.GetPageID(), entry.page.GetData())
	if err != nil {
		return err
	}

	entry.dirty = false
	entry.page.SetDirty(false)
	return nil
}

// UnpinPage unpins a page and optionally marks it dirty.
func (bp *BufferPool) UnpinPage(pageID types.PageID, dirty bool) error {
	bp.mu.Lock()
	defer bp.mu.Unlock()

	entry, ok := bp.pages[pageID]
	if !ok {
		return ErrPageNotFound
	}

	if entry.pinCount <= 0 {
		return nil // Already unpinned
	}

	entry.pinCount--
	if dirty {
		entry.dirty = true
	}

	return nil
}

// FlushPage flushes a specific page to disk.
func (bp *BufferPool) FlushPage(pageID types.PageID) error {
	bp.mu.Lock()
	defer bp.mu.Unlock()

	entry, ok := bp.pages[pageID]
	if !ok {
		return ErrPageNotFound
	}

	return bp.flushPage(entry)
}

// FlushAllPages flushes all dirty pages to disk.
func (bp *BufferPool) FlushAllPages() error {
	bp.mu.Lock()
	defer bp.mu.Unlock()

	for _, entry := range bp.pages {
		if err := bp.flushPage(entry); err != nil {
			return err
		}
	}

	return bp.diskManager.Flush()
}

// DeletePage removes a page from the buffer pool.
func (bp *BufferPool) DeletePage(pageID types.PageID) error {
	bp.mu.Lock()
	defer bp.mu.Unlock()

	entry, ok := bp.pages[pageID]
	if !ok {
		return nil // Not in pool, nothing to do
	}

	if entry.pinCount > 0 {
		return errors.New("cannot delete pinned page")
	}

	// Remove from LRU
	if entry.lruElement != nil {
		bp.lruList.Remove(entry.lruElement)
	}

	// Add frame back to free list
	bp.freeList = append(bp.freeList, entry.frameID)

	// Clear frame entry
	entry.page = nil
	entry.lruElement = nil
	entry.dirty = false

	delete(bp.pages, pageID)
	bp.diskManager.DeallocatePage(pageID)

	return nil
}

// GetPoolSize returns the buffer pool size.
func (bp *BufferPool) GetPoolSize() int {
	return bp.poolSize
}

// GetPageHits returns the number of page hits.
func (bp *BufferPool) GetPageHits() int64 {
	bp.mu.Lock()
	defer bp.mu.Unlock()
	return bp.pageHits
}

// GetPageMisses returns the number of page misses.
func (bp *BufferPool) GetPageMisses() int64 {
	bp.mu.Lock()
	defer bp.mu.Unlock()
	return bp.pageMisses
}

// GetHitRatio returns the hit ratio.
func (bp *BufferPool) GetHitRatio() float64 {
	bp.mu.Lock()
	defer bp.mu.Unlock()
	total := bp.pageHits + bp.pageMisses
	if total == 0 {
		return 0
	}
	return float64(bp.pageHits) / float64(total)
}
