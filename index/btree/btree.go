// Package btree implements a B+ Tree index for MicroDB.
// B+ Trees are the standard index structure for databases due to their
// balanced nature and efficient range queries.
package btree

import (
	"bytes"
	"encoding/binary"
	"errors"
	"sync"

	"github.com/microdb/microdb-go/internal/types"
	"github.com/microdb/microdb-go/storage/buffer"
	"github.com/microdb/microdb-go/storage/page"
)

const (
	// MaxDegree is the maximum number of children per node.
	// This determines fan-out and tree height.
	MaxDegree = 128

	// MinDegree is the minimum number of children for non-root nodes.
	MinDegree = MaxDegree / 2

	// NodeHeaderSize is the size of node header in bytes.
	NodeHeaderSize = 16
)

var (
	ErrKeyNotFound   = errors.New("key not found")
	ErrDuplicateKey  = errors.New("duplicate key")
	ErrTreeEmpty     = errors.New("tree is empty")
	ErrInvalidNode   = errors.New("invalid node")
)

// BTree represents a B+ Tree index.
type BTree struct {
	mu          sync.RWMutex
	bufferPool  *buffer.BufferPool
	rootPageID  types.PageID
	name        string
	keyType     types.ValueType
}

// NodeType indicates whether a node is internal or leaf.
type NodeType uint8

const (
	NodeTypeInternal NodeType = iota
	NodeTypeLeaf
)

// Node represents a B+ Tree node.
type Node struct {
	pageID   types.PageID
	nodeType NodeType
	numKeys  int
	keys     []types.Value
	// For internal nodes: child page IDs
	children []types.PageID
	// For leaf nodes: record IDs and next leaf pointer
	values   []types.RecordID
	nextLeaf types.PageID
}

// NewBTree creates a new B+ Tree index.
func NewBTree(name string, keyType types.ValueType, bufferPool *buffer.BufferPool) (*BTree, error) {
	bt := &BTree{
		bufferPool: bufferPool,
		name:       name,
		keyType:    keyType,
	}

	// Create root as an empty leaf node
	pg, err := bufferPool.NewPage(page.PageTypeIndex)
	if err != nil {
		return nil, err
	}

	bt.rootPageID = pg.GetPageID()

	// Initialize as empty leaf
	node := &Node{
		pageID:   bt.rootPageID,
		nodeType: NodeTypeLeaf,
		numKeys:  0,
		keys:     make([]types.Value, 0, MaxDegree-1),
		values:   make([]types.RecordID, 0, MaxDegree-1),
		nextLeaf: types.InvalidPageID,
	}

	if err := bt.writeNode(node); err != nil {
		return nil, err
	}

	bufferPool.UnpinPage(pg.GetPageID(), true)

	return bt, nil
}

// LoadBTree loads an existing B+ Tree from disk.
func LoadBTree(name string, keyType types.ValueType, rootPageID types.PageID, bufferPool *buffer.BufferPool) *BTree {
	return &BTree{
		bufferPool: bufferPool,
		rootPageID: rootPageID,
		name:       name,
		keyType:    keyType,
	}
}

// Insert inserts a key-value pair into the B+ Tree.
func (bt *BTree) Insert(key types.Value, rid types.RecordID) error {
	bt.mu.Lock()
	defer bt.mu.Unlock()

	// Read root node
	root, err := bt.readNode(bt.rootPageID)
	if err != nil {
		return err
	}

	// Check if root needs to split
	if root.numKeys >= MaxDegree-1 {
		// Create new root
		newRootPage, err := bt.bufferPool.NewPage(page.PageTypeIndex)
		if err != nil {
			return err
		}
		newRootID := newRootPage.GetPageID()

		newRoot := &Node{
			pageID:   newRootID,
			nodeType: NodeTypeInternal,
			numKeys:  0,
			keys:     make([]types.Value, 0, MaxDegree-1),
			children: []types.PageID{bt.rootPageID},
		}

		// Split the old root
		midKey, newChild, err := bt.splitChild(newRoot, 0, root)
		if err != nil {
			return err
		}

		newRoot.keys = append(newRoot.keys, midKey)
		newRoot.children = append(newRoot.children, newChild)
		newRoot.numKeys = 1

		if err := bt.writeNode(newRoot); err != nil {
			return err
		}

		bt.bufferPool.UnpinPage(newRootID, true)
		bt.rootPageID = newRootID
		root = newRoot
	}

	return bt.insertNonFull(root, key, rid)
}

// insertNonFull inserts into a node that is guaranteed not to be full.
func (bt *BTree) insertNonFull(node *Node, key types.Value, rid types.RecordID) error {
	if node.nodeType == NodeTypeLeaf {
		// Find position and insert
		pos := bt.findKeyPosition(node, key)

		// Check for duplicate
		if pos < node.numKeys && node.keys[pos].Compare(key) == 0 {
			return ErrDuplicateKey
		}

		// Insert key and value
		node.keys = append(node.keys, types.Value{})
		copy(node.keys[pos+1:], node.keys[pos:])
		node.keys[pos] = key

		node.values = append(node.values, types.RecordID{})
		copy(node.values[pos+1:], node.values[pos:])
		node.values[pos] = rid

		node.numKeys++

		return bt.writeNode(node)
	}

	// Internal node - find child to descend into
	pos := bt.findKeyPosition(node, key)
	if pos < node.numKeys && node.keys[pos].Compare(key) == 0 {
		pos++
	}

	child, err := bt.readNode(node.children[pos])
	if err != nil {
		return err
	}

	// Check if child needs to split
	if child.numKeys >= MaxDegree-1 {
		midKey, newChild, err := bt.splitChild(node, pos, child)
		if err != nil {
			return err
		}

		// Insert new key and child into parent
		node.keys = append(node.keys, types.Value{})
		copy(node.keys[pos+1:], node.keys[pos:])
		node.keys[pos] = midKey

		node.children = append(node.children, types.InvalidPageID)
		copy(node.children[pos+2:], node.children[pos+1:])
		node.children[pos+1] = newChild

		node.numKeys++

		if err := bt.writeNode(node); err != nil {
			return err
		}

		// Decide which child to descend into
		if key.Compare(midKey) > 0 {
			child, err = bt.readNode(node.children[pos+1])
			if err != nil {
				return err
			}
		}
	}

	return bt.insertNonFull(child, key, rid)
}

// splitChild splits a full child node.
func (bt *BTree) splitChild(parent *Node, childIndex int, child *Node) (types.Value, types.PageID, error) {
	// Create new sibling page
	newPage, err := bt.bufferPool.NewPage(page.PageTypeIndex)
	if err != nil {
		return types.Value{}, types.InvalidPageID, err
	}
	newPageID := newPage.GetPageID()

	mid := (MaxDegree - 1) / 2
	midKey := child.keys[mid]

	sibling := &Node{
		pageID:   newPageID,
		nodeType: child.nodeType,
		keys:     make([]types.Value, 0, MaxDegree-1),
		numKeys:  child.numKeys - mid - 1,
	}

	if child.nodeType == NodeTypeLeaf {
		// For leaf nodes, copy right half including mid key
		sibling.keys = append(sibling.keys, child.keys[mid:]...)
		sibling.values = make([]types.RecordID, 0, MaxDegree-1)
		sibling.values = append(sibling.values, child.values[mid:]...)
		sibling.numKeys = len(sibling.keys)

		// Update leaf chain
		sibling.nextLeaf = child.nextLeaf
		child.nextLeaf = newPageID

		// Truncate left child
		child.keys = child.keys[:mid]
		child.values = child.values[:mid]
		child.numKeys = mid
	} else {
		// For internal nodes
		sibling.keys = append(sibling.keys, child.keys[mid+1:]...)
		sibling.children = make([]types.PageID, 0, MaxDegree)
		sibling.children = append(sibling.children, child.children[mid+1:]...)
		sibling.numKeys = len(sibling.keys)

		child.keys = child.keys[:mid]
		child.children = child.children[:mid+1]
		child.numKeys = mid
	}

	// Write both nodes
	if err := bt.writeNode(child); err != nil {
		return types.Value{}, types.InvalidPageID, err
	}
	if err := bt.writeNode(sibling); err != nil {
		return types.Value{}, types.InvalidPageID, err
	}

	bt.bufferPool.UnpinPage(newPageID, true)

	return midKey, newPageID, nil
}

// Search searches for a key in the B+ Tree.
func (bt *BTree) Search(key types.Value) (types.RecordID, error) {
	bt.mu.RLock()
	defer bt.mu.RUnlock()

	node, err := bt.readNode(bt.rootPageID)
	if err != nil {
		return types.RecordID{}, err
	}

	// Traverse to leaf
	for node.nodeType != NodeTypeLeaf {
		pos := bt.findKeyPosition(node, key)
		if pos < node.numKeys && node.keys[pos].Compare(key) == 0 {
			pos++
		}
		node, err = bt.readNode(node.children[pos])
		if err != nil {
			return types.RecordID{}, err
		}
	}

	// Search in leaf
	pos := bt.findKeyPosition(node, key)
	if pos < node.numKeys && node.keys[pos].Compare(key) == 0 {
		return node.values[pos], nil
	}

	return types.RecordID{}, ErrKeyNotFound
}

// RangeSearch returns all records with keys in [startKey, endKey].
func (bt *BTree) RangeSearch(startKey, endKey types.Value) ([]types.RecordID, error) {
	bt.mu.RLock()
	defer bt.mu.RUnlock()

	// Find the leaf containing startKey
	node, err := bt.readNode(bt.rootPageID)
	if err != nil {
		return nil, err
	}

	for node.nodeType != NodeTypeLeaf {
		pos := bt.findKeyPosition(node, startKey)
		node, err = bt.readNode(node.children[pos])
		if err != nil {
			return nil, err
		}
	}

	// Collect all matching records
	var results []types.RecordID

	for {
		for i := 0; i < node.numKeys; i++ {
			cmpStart := node.keys[i].Compare(startKey)
			cmpEnd := node.keys[i].Compare(endKey)

			if cmpStart >= 0 && cmpEnd <= 0 {
				results = append(results, node.values[i])
			} else if cmpEnd > 0 {
				return results, nil
			}
		}

		// Move to next leaf
		if node.nextLeaf == types.InvalidPageID {
			break
		}
		node, err = bt.readNode(node.nextLeaf)
		if err != nil {
			return nil, err
		}
	}

	return results, nil
}

// Delete removes a key from the B+ Tree.
func (bt *BTree) Delete(key types.Value) error {
	bt.mu.Lock()
	defer bt.mu.Unlock()

	root, err := bt.readNode(bt.rootPageID)
	if err != nil {
		return err
	}

	if root.numKeys == 0 {
		return ErrTreeEmpty
	}

	return bt.delete(root, key)
}

// delete recursively deletes a key from the tree.
func (bt *BTree) delete(node *Node, key types.Value) error {
	pos := bt.findKeyPosition(node, key)

	if node.nodeType == NodeTypeLeaf {
		// Delete from leaf
		if pos >= node.numKeys || node.keys[pos].Compare(key) != 0 {
			return ErrKeyNotFound
		}

		// Remove key and value
		node.keys = append(node.keys[:pos], node.keys[pos+1:]...)
		node.values = append(node.values[:pos], node.values[pos+1:]...)
		node.numKeys--

		return bt.writeNode(node)
	}

	// Internal node - find and delete from appropriate child
	childIndex := pos
	if pos < node.numKeys && node.keys[pos].Compare(key) == 0 {
		childIndex = pos + 1
	}

	child, err := bt.readNode(node.children[childIndex])
	if err != nil {
		return err
	}

	// Ensure child has enough keys before descending
	if child.numKeys <= MinDegree-1 {
		child, err = bt.rebalanceChild(node, childIndex)
		if err != nil {
			return err
		}
	}

	return bt.delete(child, key)
}

// rebalanceChild ensures a child has enough keys by borrowing or merging.
func (bt *BTree) rebalanceChild(parent *Node, childIndex int) (*Node, error) {
	child, err := bt.readNode(parent.children[childIndex])
	if err != nil {
		return nil, err
	}

	// Try to borrow from left sibling
	if childIndex > 0 {
		leftSibling, err := bt.readNode(parent.children[childIndex-1])
		if err != nil {
			return nil, err
		}
		if leftSibling.numKeys > MinDegree-1 {
			return bt.borrowFromLeft(parent, childIndex, child, leftSibling)
		}
	}

	// Try to borrow from right sibling
	if childIndex < len(parent.children)-1 {
		rightSibling, err := bt.readNode(parent.children[childIndex+1])
		if err != nil {
			return nil, err
		}
		if rightSibling.numKeys > MinDegree-1 {
			return bt.borrowFromRight(parent, childIndex, child, rightSibling)
		}

		// Merge with right sibling
		return bt.mergeNodes(parent, childIndex, child, rightSibling)
	}

	// Merge with left sibling
	if childIndex > 0 {
		leftSibling, err := bt.readNode(parent.children[childIndex-1])
		if err != nil {
			return nil, err
		}
		return bt.mergeNodes(parent, childIndex-1, leftSibling, child)
	}

	return child, nil
}

// borrowFromLeft borrows a key from the left sibling.
func (bt *BTree) borrowFromLeft(parent *Node, childIndex int, child, leftSibling *Node) (*Node, error) {
	if child.nodeType == NodeTypeLeaf {
		// Move last key from left sibling to child
		child.keys = append([]types.Value{leftSibling.keys[leftSibling.numKeys-1]}, child.keys...)
		child.values = append([]types.RecordID{leftSibling.values[leftSibling.numKeys-1]}, child.values...)

		leftSibling.keys = leftSibling.keys[:leftSibling.numKeys-1]
		leftSibling.values = leftSibling.values[:leftSibling.numKeys-1]

		parent.keys[childIndex-1] = child.keys[0]
	} else {
		// Move last key from parent to child
		child.keys = append([]types.Value{parent.keys[childIndex-1]}, child.keys...)
		child.children = append([]types.PageID{leftSibling.children[leftSibling.numKeys]}, child.children...)

		// Move last key from left sibling to parent
		parent.keys[childIndex-1] = leftSibling.keys[leftSibling.numKeys-1]

		leftSibling.keys = leftSibling.keys[:leftSibling.numKeys-1]
		leftSibling.children = leftSibling.children[:leftSibling.numKeys]
	}

	child.numKeys++
	leftSibling.numKeys--

	bt.writeNode(child)
	bt.writeNode(leftSibling)
	bt.writeNode(parent)

	return child, nil
}

// borrowFromRight borrows a key from the right sibling.
func (bt *BTree) borrowFromRight(parent *Node, childIndex int, child, rightSibling *Node) (*Node, error) {
	if child.nodeType == NodeTypeLeaf {
		// Move first key from right sibling to child
		child.keys = append(child.keys, rightSibling.keys[0])
		child.values = append(child.values, rightSibling.values[0])

		rightSibling.keys = rightSibling.keys[1:]
		rightSibling.values = rightSibling.values[1:]

		parent.keys[childIndex] = rightSibling.keys[0]
	} else {
		// Move key from parent to child
		child.keys = append(child.keys, parent.keys[childIndex])
		child.children = append(child.children, rightSibling.children[0])

		// Move first key from right sibling to parent
		parent.keys[childIndex] = rightSibling.keys[0]

		rightSibling.keys = rightSibling.keys[1:]
		rightSibling.children = rightSibling.children[1:]
	}

	child.numKeys++
	rightSibling.numKeys--

	bt.writeNode(child)
	bt.writeNode(rightSibling)
	bt.writeNode(parent)

	return child, nil
}

// mergeNodes merges two sibling nodes.
func (bt *BTree) mergeNodes(parent *Node, leftIndex int, left, right *Node) (*Node, error) {
	if left.nodeType == NodeTypeLeaf {
		// Append right to left
		left.keys = append(left.keys, right.keys...)
		left.values = append(left.values, right.values...)
		left.nextLeaf = right.nextLeaf
	} else {
		// Add parent key and right keys to left
		left.keys = append(left.keys, parent.keys[leftIndex])
		left.keys = append(left.keys, right.keys...)
		left.children = append(left.children, right.children...)
	}

	left.numKeys = len(left.keys)

	// Remove key and child from parent
	parent.keys = append(parent.keys[:leftIndex], parent.keys[leftIndex+1:]...)
	parent.children = append(parent.children[:leftIndex+1], parent.children[leftIndex+2:]...)
	parent.numKeys--

	// Delete right node page
	bt.bufferPool.DeletePage(right.pageID)

	bt.writeNode(left)
	bt.writeNode(parent)

	return left, nil
}

// findKeyPosition finds the position where key should be inserted.
func (bt *BTree) findKeyPosition(node *Node, key types.Value) int {
	// Binary search
	lo, hi := 0, node.numKeys
	for lo < hi {
		mid := (lo + hi) / 2
		if node.keys[mid].Compare(key) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// readNode reads a node from disk.
func (bt *BTree) readNode(pageID types.PageID) (*Node, error) {
	pg, err := bt.bufferPool.FetchPage(pageID)
	if err != nil {
		return nil, err
	}
	defer bt.bufferPool.UnpinPage(pageID, false)

	return bt.deserializeNode(pageID, pg.GetData())
}

// writeNode writes a node to disk.
func (bt *BTree) writeNode(node *Node) error {
	pg, err := bt.bufferPool.FetchPage(node.pageID)
	if err != nil {
		return err
	}

	data := bt.serializeNode(node)
	copy(pg.GetData(), data)

	bt.bufferPool.UnpinPage(node.pageID, true)
	return nil
}

// serializeNode serializes a node to bytes.
func (bt *BTree) serializeNode(node *Node) []byte {
	buf := new(bytes.Buffer)

	// Header
	binary.Write(buf, binary.LittleEndian, uint8(node.nodeType))
	binary.Write(buf, binary.LittleEndian, uint16(node.numKeys))
	binary.Write(buf, binary.LittleEndian, uint32(node.nextLeaf))

	// Keys
	for i := 0; i < node.numKeys; i++ {
		buf.Write(node.keys[i].Serialize())
	}

	// Children or values
	if node.nodeType == NodeTypeInternal {
		for i := 0; i <= node.numKeys; i++ {
			binary.Write(buf, binary.LittleEndian, uint32(node.children[i]))
		}
	} else {
		for i := 0; i < node.numKeys; i++ {
			binary.Write(buf, binary.LittleEndian, uint32(node.values[i].PageID))
			binary.Write(buf, binary.LittleEndian, uint16(node.values[i].SlotID))
		}
	}

	// Pad to page size
	data := buf.Bytes()
	if len(data) < page.PageSize {
		data = append(data, make([]byte, page.PageSize-len(data))...)
	}

	return data
}

// deserializeNode deserializes a node from bytes.
func (bt *BTree) deserializeNode(pageID types.PageID, data []byte) (*Node, error) {
	node := &Node{pageID: pageID}

	offset := 0

	// Header
	node.nodeType = NodeType(data[offset])
	offset++
	node.numKeys = int(binary.LittleEndian.Uint16(data[offset:]))
	offset += 2
	node.nextLeaf = types.PageID(binary.LittleEndian.Uint32(data[offset:]))
	offset += 4

	// Keys
	node.keys = make([]types.Value, node.numKeys)
	for i := 0; i < node.numKeys; i++ {
		key, n := types.DeserializeValue(data[offset:])
		node.keys[i] = key
		offset += n
	}

	// Children or values
	if node.nodeType == NodeTypeInternal {
		node.children = make([]types.PageID, node.numKeys+1)
		for i := 0; i <= node.numKeys; i++ {
			node.children[i] = types.PageID(binary.LittleEndian.Uint32(data[offset:]))
			offset += 4
		}
	} else {
		node.values = make([]types.RecordID, node.numKeys)
		for i := 0; i < node.numKeys; i++ {
			node.values[i].PageID = types.PageID(binary.LittleEndian.Uint32(data[offset:]))
			offset += 4
			node.values[i].SlotID = types.SlotID(binary.LittleEndian.Uint16(data[offset:]))
			offset += 2
		}
	}

	return node, nil
}

// GetRootPageID returns the root page ID.
func (bt *BTree) GetRootPageID() types.PageID {
	bt.mu.RLock()
	defer bt.mu.RUnlock()
	return bt.rootPageID
}

// GetName returns the index name.
func (bt *BTree) GetName() string {
	return bt.name
}

// ScanAll returns all key-value pairs in sorted order.
func (bt *BTree) ScanAll() ([]types.Value, []types.RecordID, error) {
	bt.mu.RLock()
	defer bt.mu.RUnlock()

	// Find leftmost leaf
	node, err := bt.readNode(bt.rootPageID)
	if err != nil {
		return nil, nil, err
	}

	for node.nodeType != NodeTypeLeaf {
		node, err = bt.readNode(node.children[0])
		if err != nil {
			return nil, nil, err
		}
	}

	var keys []types.Value
	var values []types.RecordID

	// Traverse all leaves
	for {
		keys = append(keys, node.keys...)
		values = append(values, node.values...)

		if node.nextLeaf == types.InvalidPageID {
			break
		}
		node, err = bt.readNode(node.nextLeaf)
		if err != nil {
			return nil, nil, err
		}
	}

	return keys, values, nil
}
