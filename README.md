# MicroDB - A Database Engine from Scratch

MicroDB is an educational database engine written in Go. It implements the core components of a relational database system including storage, indexing, query processing, and transaction management.

## Features

- **Page-based Storage Engine** - Fixed-size 4KB pages with slotted page layout
- **Buffer Pool Manager** - LRU-based page caching with configurable pool size
- **B+ Tree Index** - Balanced tree structure supporting insertions, deletions, and range queries
- **SQL Query Parser** - Supports SELECT, INSERT, UPDATE, DELETE, CREATE TABLE/INDEX
- **Query Executor** - Table scans, index scans, filtering, sorting, joins
- **ACID Transactions** - Write-ahead logging (WAL) for durability and crash recovery
- **Concurrency Control** - Lock manager with deadlock detection

## Architecture

```
┌─────────────────────────────────────────────────────────────┐
│                      SQL Interface                          │
│                    (Query Parser)                           │
└─────────────────────────┬───────────────────────────────────┘
                          │
┌─────────────────────────▼───────────────────────────────────┐
│                    Query Executor                            │
│         (Table Scan, Index Scan, Filter, Sort, Join)        │
└─────────────────────────┬───────────────────────────────────┘
                          │
┌─────────────────────────▼───────────────────────────────────┐
│                  Access Methods                              │
│              (Table Manager, B+ Tree)                        │
└───────┬─────────────────────────────────────────┬───────────┘
        │                                         │
┌───────▼───────────────────┐     ┌──────────────▼────────────┐
│   Transaction Manager     │     │     Buffer Pool Manager   │
│   (WAL, Lock Manager)     │     │     (LRU Eviction)        │
└───────┬───────────────────┘     └──────────────┬────────────┘
        │                                         │
┌───────▼─────────────────────────────────────────▼───────────┐
│                     Disk Manager                             │
│                  (Page Read/Write)                           │
└─────────────────────────────────────────────────────────────┘
```

## Components

### Storage Layer

#### Page (`storage/page/`)
- Fixed 4KB pages with slotted page layout
- Header contains: PageID, PageType, FreeSpace, SlotCount, LSN
- Slot directory grows from header, records grow from page end
- Supports insert, update, delete, and compaction

#### Disk Manager (`storage/disk/`)
- Manages reading/writing pages to/from disk
- Handles page allocation
- Tracks I/O statistics

#### Buffer Pool (`storage/buffer/`)
- Caches pages in memory
- LRU eviction policy for unpinned pages
- Pin/unpin semantics for page lifecycle management
- Dirty page tracking for write-back

### Index Layer

#### B+ Tree (`index/btree/`)
- Balanced tree structure for efficient lookups
- Supports integer and string keys
- Operations: Insert, Delete, Search, Range Search
- Leaf nodes form a linked list for efficient range scans
- Configurable maximum degree (fan-out)

### Query Layer

#### Parser (`query/parser/`)
- Recursive descent parser for SQL
- Lexer tokenizes input into keywords, identifiers, operators, literals
- Produces Abstract Syntax Tree (AST)
- Supports:
  - SELECT with WHERE, ORDER BY, LIMIT, DISTINCT, JOIN
  - INSERT with multiple rows
  - UPDATE with SET and WHERE
  - DELETE with WHERE
  - CREATE TABLE/INDEX
  - DROP TABLE

#### AST (`query/ast/`)
- Statement types: Select, Insert, Update, Delete, CreateTable, CreateIndex, DropTable
- Expression types: Column, Literal, Binary, Unary, Function, Between, List
- Operators: =, !=, <, <=, >, >=, AND, OR, NOT, LIKE, IN, BETWEEN, IS NULL

#### Executor (`query/executor/`)
- Interprets AST and executes operations
- Table scans iterate through pages
- Index scans use B+ tree for point/range lookups
- Nested loop joins for multi-table queries
- Sorting using Go's sort package
- Expression evaluation for WHERE and projections

### Transaction Layer

#### WAL (`txn/wal/`)
- Write-ahead logging for durability
- Log record types: Begin, Commit, Abort, Insert, Delete, Update, Checkpoint
- Before and after images for UNDO/REDO
- Buffered writes with force on commit
- ARIES-style recovery (Analysis, Redo, Undo phases)

#### Lock Manager (`txn/lock/`)
- Two lock modes: Shared (S) and Exclusive (X)
- Lock compatibility matrix:
  - S + S = compatible (multiple readers)
  - S + X, X + S, X + X = incompatible
- Wait-for graph for deadlock detection
- Configurable timeout for lock acquisition

#### Transaction Manager (`txn/`)
- Begin/Commit/Abort operations
- Coordinates WAL logging and lock management
- Tracks active transactions

## Usage

```go
package main

import (
    "fmt"
    microdb "github.com/microdb/microdb-go"
)

func main() {
    // Open database
    config := microdb.DefaultConfig("./data")
    db, err := microdb.Open(config)
    if err != nil {
        panic(err)
    }
    defer db.Close()

    // Create table
    db.Execute("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")

    // Insert data
    db.Execute("INSERT INTO users VALUES (1, 'Alice', 30)")
    db.Execute("INSERT INTO users VALUES (2, 'Bob', 25)")

    // Query data
    result, _ := db.Execute("SELECT * FROM users WHERE age > 20 ORDER BY name")
    for _, row := range result.Rows {
        fmt.Printf("ID: %d, Name: %s, Age: %d\n",
            row.Values[0].IntVal,
            row.Values[1].StrVal,
            row.Values[2].IntVal)
    }

    // Create index for faster lookups
    db.Execute("CREATE INDEX idx_age ON users (age)")

    // Update
    db.Execute("UPDATE users SET age = 31 WHERE name = 'Alice'")

    // Delete
    db.Execute("DELETE FROM users WHERE id = 2")

    // Checkpoint (flush to disk)
    db.Checkpoint()
}
```

## Building and Testing

```bash
# Build
go build ./...

# Run all tests
go test ./...

# Run tests with verbose output
go test -v ./...

# Run benchmarks
go test -bench=. ./benchmark/

# Run specific package tests
go test -v ./storage/page/
go test -v ./index/btree/
go test -v ./query/parser/
go test -v ./txn/wal/
```

## Design Decisions

### Page Size (4KB)
- Matches common OS page sizes and disk sector sizes
- Balances I/O efficiency with memory usage
- Allows reasonable number of records per page

### Slotted Page Layout
- Variable-length records supported efficiently
- Slot directory enables in-place updates (when record shrinks)
- Compaction reclaims fragmented space

### B+ Tree for Indexing
- Excellent for range queries (leaf-level linked list)
- High fan-out keeps tree height low
- Standard choice for database indexes

### Write-Ahead Logging
- Ensures durability (D in ACID)
- Enables crash recovery
- Before/after images support UNDO and REDO

### Two-Phase Locking (2PL)
- Guarantees serializability
- Growing phase: acquire locks
- Shrinking phase: release locks (at commit/abort)

## Limitations

This is an educational implementation with intentional simplifications:

- **Single-file storage** - No tablespace management
- **Simple catalog** - In-memory only, not persisted
- **Basic types** - INTEGER, TEXT, BOOLEAN only
- **Simple joins** - Nested loop only, no hash or merge joins
- **No query optimizer** - No cost-based optimization
- **Limited SQL** - No subqueries, aggregations, GROUP BY
- **No MVCC** - Uses lock-based concurrency control

## Project Structure

```
microdb-go/
├── microdb.go              # Main database interface
├── internal/
│   └── types/              # Common types (Value, RecordID, etc.)
├── storage/
│   ├── page/               # Page implementation
│   ├── disk/               # Disk manager
│   └── buffer/             # Buffer pool manager
├── index/
│   └── btree/              # B+ Tree implementation
├── query/
│   ├── ast/                # Abstract syntax tree
│   ├── parser/             # SQL parser
│   └── executor/           # Query executor
├── txn/
│   ├── transaction.go      # Transaction manager
│   ├── wal/                # Write-ahead logging
│   └── lock/               # Lock manager
└── benchmark/              # Performance benchmarks
```

## Learning Outcomes

Building this database teaches:

1. **Storage Systems**
   - How databases manage data on disk
   - Page-based I/O and buffer management
   - Space management and record layouts

2. **Data Structures**
   - B+ Tree implementation and balancing
   - Hash tables for lock management
   - Graph algorithms for deadlock detection

3. **Query Processing**
   - Lexing and parsing techniques
   - AST design and traversal
   - Query execution strategies

4. **Transaction Management**
   - ACID properties implementation
   - Write-ahead logging mechanics
   - Concurrency control protocols

5. **Systems Programming**
   - File I/O and synchronization
   - Memory management
   - Concurrent programming in Go

## References

- Database Internals by Alex Petrov
- Architecture of a Database System (Hellerstein, Stonebraker, Hamilton)
- CMU 15-445/645 Database Systems course
- SQLite documentation and source code
