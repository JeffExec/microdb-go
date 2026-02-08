// Package page implements page-based storage for MicroDB.
// Pages are the fundamental unit of storage - fixed-size blocks that hold data.
package page

import (
	"encoding/binary"
	"errors"
	"sync"

	"github.com/microdb/microdb-go/internal/types"
)

const (
	// PageSize is the size of a database page in bytes (4KB).
	PageSize = 4096

	// HeaderSize is the size of the page header.
	HeaderSize = 24

	// SlotSize is the size of each slot entry in the slot array.
	SlotSize = 4
)

// PageType indicates the type of page.
type PageType uint8

const (
	PageTypeData PageType = iota
	PageTypeIndex
	PageTypeFree
	PageTypeOverflow
)

var (
	ErrPageFull     = errors.New("page is full")
	ErrSlotNotFound = errors.New("slot not found")
	ErrInvalidSlot  = errors.New("invalid slot")
)

// Page represents a database page.
// Layout:
//   - Header (24 bytes): PageID(4) + PageType(1) + Flags(1) + FreeSpace(2) + SlotCount(2) + FreeStart(2) + FreeEnd(2) + LSN(8) + Reserved(2)
//   - Slot Array (grows downward from header): Each slot is 4 bytes (offset:2 + length:2)
//   - Free Space (middle)
//   - Records (grow upward from end of page)
type Page struct {
	mu   sync.RWMutex
	data [PageSize]byte

	// Cached header values
	pageID    types.PageID
	pageType  PageType
	flags     uint8
	freeSpace uint16 // Total free space
	slotCount uint16 // Number of slots
	freeStart uint16 // Start of free space (after slot array)
	freeEnd   uint16 // End of free space (before records)
	lsn       types.LSN
	dirty     bool
	pinCount  int
}

// Slot represents a slot entry pointing to a record.
type Slot struct {
	Offset uint16 // Offset of record from start of page
	Length uint16 // Length of record in bytes
}

// NewPage creates a new empty page with the given ID.
func NewPage(pageID types.PageID, pageType PageType) *Page {
	p := &Page{
		pageID:    pageID,
		pageType:  pageType,
		freeStart: HeaderSize,
		freeEnd:   PageSize,
		freeSpace: PageSize - HeaderSize,
	}
	p.serializeHeader()
	return p
}

// NewPageFromData creates a page from existing data.
func NewPageFromData(pageID types.PageID, data []byte) *Page {
	p := &Page{pageID: pageID}
	copy(p.data[:], data)
	p.deserializeHeader()
	return p
}

// serializeHeader writes header values to the data buffer.
func (p *Page) serializeHeader() {
	binary.LittleEndian.PutUint32(p.data[0:4], uint32(p.pageID))
	p.data[4] = byte(p.pageType)
	p.data[5] = p.flags
	binary.LittleEndian.PutUint16(p.data[6:8], p.freeSpace)
	binary.LittleEndian.PutUint16(p.data[8:10], p.slotCount)
	binary.LittleEndian.PutUint16(p.data[10:12], p.freeStart)
	binary.LittleEndian.PutUint16(p.data[12:14], p.freeEnd)
	binary.LittleEndian.PutUint64(p.data[14:22], uint64(p.lsn))
	// Reserved: 22-24
}

// deserializeHeader reads header values from the data buffer.
func (p *Page) deserializeHeader() {
	p.pageID = types.PageID(binary.LittleEndian.Uint32(p.data[0:4]))
	p.pageType = PageType(p.data[4])
	p.flags = p.data[5]
	p.freeSpace = binary.LittleEndian.Uint16(p.data[6:8])
	p.slotCount = binary.LittleEndian.Uint16(p.data[8:10])
	p.freeStart = binary.LittleEndian.Uint16(p.data[10:12])
	p.freeEnd = binary.LittleEndian.Uint16(p.data[12:14])
	p.lsn = types.LSN(binary.LittleEndian.Uint64(p.data[14:22]))
}

// GetPageID returns the page ID.
func (p *Page) GetPageID() types.PageID {
	return p.pageID
}

// GetPageType returns the page type.
func (p *Page) GetPageType() PageType {
	return p.pageType
}

// GetFreeSpace returns the amount of free space.
func (p *Page) GetFreeSpace() uint16 {
	return p.freeSpace
}

// GetSlotCount returns the number of slots.
func (p *Page) GetSlotCount() uint16 {
	return p.slotCount
}

// GetLSN returns the page's LSN.
func (p *Page) GetLSN() types.LSN {
	return p.lsn
}

// SetLSN sets the page's LSN.
func (p *Page) SetLSN(lsn types.LSN) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lsn = lsn
	p.dirty = true
	p.serializeHeader()
}

// IsDirty returns whether the page has been modified.
func (p *Page) IsDirty() bool {
	return p.dirty
}

// SetDirty marks the page as dirty.
func (p *Page) SetDirty(dirty bool) {
	p.dirty = dirty
}

// GetData returns the raw page data.
func (p *Page) GetData() []byte {
	return p.data[:]
}

// Pin increments the pin count.
func (p *Page) Pin() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pinCount++
}

// Unpin decrements the pin count.
func (p *Page) Unpin() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pinCount > 0 {
		p.pinCount--
	}
}

// GetPinCount returns the pin count.
func (p *Page) GetPinCount() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.pinCount
}

// InsertRecord inserts a record into the page and returns the slot ID.
func (p *Page) InsertRecord(record []byte) (types.SlotID, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	recordLen := uint16(len(record))
	requiredSpace := recordLen + SlotSize

	if p.freeSpace < requiredSpace {
		return 0, ErrPageFull
	}

	// Find a free slot or create a new one
	slotID := p.findFreeSlot()
	if slotID == types.SlotID(p.slotCount) {
		// Need to create a new slot
		p.slotCount++
		p.freeStart = HeaderSize + (p.slotCount * SlotSize)
	}

	// Allocate space for record at the end
	p.freeEnd -= recordLen
	recordOffset := p.freeEnd

	// Write the record
	copy(p.data[recordOffset:], record)

	// Write the slot
	p.setSlot(slotID, Slot{Offset: recordOffset, Length: recordLen})

	// Update free space
	p.freeSpace = p.freeEnd - p.freeStart
	p.dirty = true
	p.serializeHeader()

	return slotID, nil
}

// findFreeSlot finds a free slot (marked with offset=0, length=0) or returns slotCount.
func (p *Page) findFreeSlot() types.SlotID {
	for i := uint16(0); i < p.slotCount; i++ {
		slot := p.getSlot(types.SlotID(i))
		if slot.Offset == 0 && slot.Length == 0 {
			return types.SlotID(i)
		}
	}
	return types.SlotID(p.slotCount)
}

// getSlot reads a slot entry.
func (p *Page) getSlot(slotID types.SlotID) Slot {
	offset := HeaderSize + uint16(slotID)*SlotSize
	return Slot{
		Offset: binary.LittleEndian.Uint16(p.data[offset : offset+2]),
		Length: binary.LittleEndian.Uint16(p.data[offset+2 : offset+4]),
	}
}

// setSlot writes a slot entry.
func (p *Page) setSlot(slotID types.SlotID, slot Slot) {
	offset := HeaderSize + uint16(slotID)*SlotSize
	binary.LittleEndian.PutUint16(p.data[offset:offset+2], slot.Offset)
	binary.LittleEndian.PutUint16(p.data[offset+2:offset+4], slot.Length)
}

// GetRecord retrieves a record by slot ID.
func (p *Page) GetRecord(slotID types.SlotID) ([]byte, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if uint16(slotID) >= p.slotCount {
		return nil, ErrSlotNotFound
	}

	slot := p.getSlot(slotID)
	if slot.Offset == 0 && slot.Length == 0 {
		return nil, ErrSlotNotFound // Deleted slot
	}

	record := make([]byte, slot.Length)
	copy(record, p.data[slot.Offset:slot.Offset+slot.Length])
	return record, nil
}

// UpdateRecord updates a record in place if it fits, otherwise returns error.
func (p *Page) UpdateRecord(slotID types.SlotID, record []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if uint16(slotID) >= p.slotCount {
		return ErrSlotNotFound
	}

	slot := p.getSlot(slotID)
	if slot.Offset == 0 && slot.Length == 0 {
		return ErrSlotNotFound
	}

	// For simplicity, require same size. In production, handle compaction.
	if uint16(len(record)) > slot.Length {
		return ErrPageFull
	}

	// Write the record
	copy(p.data[slot.Offset:], record)

	// Update slot length if smaller
	if uint16(len(record)) < slot.Length {
		slot.Length = uint16(len(record))
		p.setSlot(slotID, slot)
	}

	p.dirty = true
	return nil
}

// DeleteRecord marks a record as deleted.
func (p *Page) DeleteRecord(slotID types.SlotID) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if uint16(slotID) >= p.slotCount {
		return ErrSlotNotFound
	}

	slot := p.getSlot(slotID)
	if slot.Offset == 0 && slot.Length == 0 {
		return ErrSlotNotFound // Already deleted
	}

	// Mark slot as free (we don't actually reclaim space until compaction)
	p.setSlot(slotID, Slot{Offset: 0, Length: 0})
	p.dirty = true

	return nil
}

// IterateRecords iterates over all non-deleted records.
func (p *Page) IterateRecords(fn func(slotID types.SlotID, record []byte) bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	for i := uint16(0); i < p.slotCount; i++ {
		slot := p.getSlot(types.SlotID(i))
		if slot.Offset != 0 || slot.Length != 0 {
			record := make([]byte, slot.Length)
			copy(record, p.data[slot.Offset:slot.Offset+slot.Length])
			if !fn(types.SlotID(i), record) {
				break
			}
		}
	}
}

// Compact reorganizes the page to reclaim fragmented space.
func (p *Page) Compact() {
	p.mu.Lock()
	defer p.mu.Unlock()

	// Collect all live records
	type recordEntry struct {
		slotID types.SlotID
		data   []byte
	}
	var records []recordEntry

	for i := uint16(0); i < p.slotCount; i++ {
		slot := p.getSlot(types.SlotID(i))
		if slot.Offset != 0 || slot.Length != 0 {
			record := make([]byte, slot.Length)
			copy(record, p.data[slot.Offset:slot.Offset+slot.Length])
			records = append(records, recordEntry{types.SlotID(i), record})
		}
	}

	// Reset page (keep header info)
	p.freeEnd = PageSize

	// Rewrite records
	for _, entry := range records {
		p.freeEnd -= uint16(len(entry.data))
		copy(p.data[p.freeEnd:], entry.data)
		p.setSlot(entry.slotID, Slot{Offset: p.freeEnd, Length: uint16(len(entry.data))})
	}

	p.freeSpace = p.freeEnd - p.freeStart
	p.dirty = true
	p.serializeHeader()
}
