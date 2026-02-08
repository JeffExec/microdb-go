// Package types defines fundamental types used across MicroDB.
package types

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// PageID uniquely identifies a page in the database file.
type PageID uint32

// TransactionID uniquely identifies a transaction.
type TransactionID uint64

// LSN (Log Sequence Number) identifies a position in the WAL.
type LSN uint64

// SlotID identifies a slot within a page.
type SlotID uint16

// RecordID uniquely identifies a record (page + slot).
type RecordID struct {
	PageID PageID
	SlotID SlotID
}

// InvalidPageID represents an invalid page.
const InvalidPageID PageID = 0

// InvalidTxnID represents an invalid transaction.
const InvalidTxnID TransactionID = 0

// InvalidLSN represents an invalid LSN.
const InvalidLSN LSN = 0

// Value represents a database value that can be of different types.
type Value struct {
	Type    ValueType
	IntVal  int64
	StrVal  string
	BoolVal bool
	IsNull  bool
}

// ValueType enumerates the supported value types.
type ValueType uint8

const (
	TypeNull ValueType = iota
	TypeInt
	TypeString
	TypeBool
)

// NewIntValue creates a new integer value.
func NewIntValue(v int64) Value {
	return Value{Type: TypeInt, IntVal: v}
}

// NewStringValue creates a new string value.
func NewStringValue(v string) Value {
	return Value{Type: TypeString, StrVal: v}
}

// NewBoolValue creates a new boolean value.
func NewBoolValue(v bool) Value {
	return Value{Type: TypeBool, BoolVal: v}
}

// NewNullValue creates a new null value.
func NewNullValue() Value {
	return Value{Type: TypeNull, IsNull: true}
}

// Compare compares two values. Returns -1, 0, or 1.
func (v Value) Compare(other Value) int {
	if v.IsNull && other.IsNull {
		return 0
	}
	if v.IsNull {
		return -1
	}
	if other.IsNull {
		return 1
	}

	switch v.Type {
	case TypeInt:
		if v.IntVal < other.IntVal {
			return -1
		} else if v.IntVal > other.IntVal {
			return 1
		}
		return 0
	case TypeString:
		return bytes.Compare([]byte(v.StrVal), []byte(other.StrVal))
	case TypeBool:
		if v.BoolVal == other.BoolVal {
			return 0
		}
		if !v.BoolVal {
			return -1
		}
		return 1
	}
	return 0
}

// String returns a string representation of the value.
func (v Value) String() string {
	if v.IsNull {
		return "NULL"
	}
	switch v.Type {
	case TypeInt:
		return fmt.Sprintf("%d", v.IntVal)
	case TypeString:
		return v.StrVal
	case TypeBool:
		return fmt.Sprintf("%t", v.BoolVal)
	default:
		return "UNKNOWN"
	}
}

// Serialize serializes a value to bytes.
func (v Value) Serialize() []byte {
	buf := new(bytes.Buffer)
	binary.Write(buf, binary.LittleEndian, v.Type)
	binary.Write(buf, binary.LittleEndian, v.IsNull)

	if !v.IsNull {
		switch v.Type {
		case TypeInt:
			binary.Write(buf, binary.LittleEndian, v.IntVal)
		case TypeString:
			binary.Write(buf, binary.LittleEndian, uint32(len(v.StrVal)))
			buf.WriteString(v.StrVal)
		case TypeBool:
			binary.Write(buf, binary.LittleEndian, v.BoolVal)
		}
	}
	return buf.Bytes()
}

// DeserializeValue deserializes a value from bytes.
func DeserializeValue(data []byte) (Value, int) {
	var v Value
	offset := 0

	v.Type = ValueType(data[offset])
	offset++
	v.IsNull = data[offset] != 0
	offset++

	if !v.IsNull {
		switch v.Type {
		case TypeInt:
			v.IntVal = int64(binary.LittleEndian.Uint64(data[offset:]))
			offset += 8
		case TypeString:
			strLen := binary.LittleEndian.Uint32(data[offset:])
			offset += 4
			v.StrVal = string(data[offset : offset+int(strLen)])
			offset += int(strLen)
		case TypeBool:
			v.BoolVal = data[offset] != 0
			offset++
		}
	}
	return v, offset
}

// Row represents a database row.
type Row struct {
	Values []Value
}

// Schema represents a table schema.
type Schema struct {
	TableName string
	Columns   []Column
}

// Column represents a column definition.
type Column struct {
	Name     string
	Type     ValueType
	Nullable bool
	PK       bool // Primary key
}

// GetColumnIndex returns the index of a column by name, or -1 if not found.
func (s *Schema) GetColumnIndex(name string) int {
	for i, col := range s.Columns {
		if col.Name == name {
			return i
		}
	}
	return -1
}
