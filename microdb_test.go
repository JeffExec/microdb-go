package microdb

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func setupTestDB(t *testing.T) (*DB, func()) {
	tmpDir, err := os.MkdirTemp("", "microdb-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}

	config := DefaultConfig(tmpDir)
	db, err := Open(config)
	if err != nil {
		os.RemoveAll(tmpDir)
		t.Fatalf("failed to open database: %v", err)
	}

	cleanup := func() {
		db.Close()
		os.RemoveAll(tmpDir)
	}

	return db, cleanup
}

func TestDatabaseOpenClose(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	if db == nil {
		t.Fatal("database is nil")
	}

	stats := db.Stats()
	if stats.BufferPoolSize != DefaultBufferPoolSize {
		t.Errorf("expected buffer pool size %d, got %d", DefaultBufferPoolSize, stats.BufferPoolSize)
	}
}

func TestCreateTable(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	result, err := db.Execute("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")
	if err != nil {
		t.Fatalf("CREATE TABLE failed: %v", err)
	}

	if result.Message != "Table users created" {
		t.Errorf("unexpected message: %s", result.Message)
	}

	tables := db.ListTables()
	if len(tables) != 1 || tables[0] != "users" {
		t.Errorf("expected [users], got %v", tables)
	}
}

func TestInsertAndSelect(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	// Create table
	_, err := db.Execute("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, age INTEGER)")
	if err != nil {
		t.Fatalf("CREATE TABLE failed: %v", err)
	}

	// Insert data
	_, err = db.Execute("INSERT INTO users VALUES (1, 'Alice', 30)")
	if err != nil {
		t.Fatalf("INSERT failed: %v", err)
	}

	_, err = db.Execute("INSERT INTO users VALUES (2, 'Bob', 25)")
	if err != nil {
		t.Fatalf("INSERT failed: %v", err)
	}

	// Select all
	result, err := db.Execute("SELECT * FROM users")
	if err != nil {
		t.Fatalf("SELECT failed: %v", err)
	}

	if result.RowCount != 2 {
		t.Errorf("expected 2 rows, got %d", result.RowCount)
	}

	if len(result.Columns) != 3 {
		t.Errorf("expected 3 columns, got %d", len(result.Columns))
	}
}

func TestSelectWithWhere(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	// Setup
	db.Execute("CREATE TABLE products (id INTEGER, name TEXT, price INTEGER)")
	db.Execute("INSERT INTO products VALUES (1, 'Apple', 100)")
	db.Execute("INSERT INTO products VALUES (2, 'Banana', 50)")
	db.Execute("INSERT INTO products VALUES (3, 'Cherry', 150)")

	// Test WHERE clause
	result, err := db.Execute("SELECT * FROM products WHERE price > 75")
	if err != nil {
		t.Fatalf("SELECT failed: %v", err)
	}

	if result.RowCount != 2 {
		t.Errorf("expected 2 rows where price > 75, got %d", result.RowCount)
	}
}

func TestSelectWithOrderBy(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE scores (name TEXT, score INTEGER)")
	db.Execute("INSERT INTO scores VALUES ('Alice', 85)")
	db.Execute("INSERT INTO scores VALUES ('Bob', 92)")
	db.Execute("INSERT INTO scores VALUES ('Charlie', 78)")

	result, err := db.Execute("SELECT * FROM scores ORDER BY score DESC")
	if err != nil {
		t.Fatalf("SELECT failed: %v", err)
	}

	if result.RowCount != 3 {
		t.Fatalf("expected 3 rows, got %d", result.RowCount)
	}

	// Verify order
	scores := []int64{92, 85, 78}
	for i, row := range result.Rows {
		if row.Values[1].IntVal != scores[i] {
			t.Errorf("row %d: expected score %d, got %d", i, scores[i], row.Values[1].IntVal)
		}
	}
}

func TestSelectWithLimit(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE items (id INTEGER)")
	for i := 1; i <= 10; i++ {
		db.Execute(fmt.Sprintf("INSERT INTO items VALUES (%d)", i))
	}

	result, err := db.Execute("SELECT * FROM items LIMIT 5")
	if err != nil {
		t.Fatalf("SELECT failed: %v", err)
	}

	if result.RowCount != 5 {
		t.Errorf("expected 5 rows with LIMIT 5, got %d", result.RowCount)
	}
}

func TestUpdate(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE users (id INTEGER, name TEXT)")
	db.Execute("INSERT INTO users VALUES (1, 'Alice')")
	db.Execute("INSERT INTO users VALUES (2, 'Bob')")

	result, err := db.Execute("UPDATE users SET name = 'Alicia' WHERE id = 1")
	if err != nil {
		t.Fatalf("UPDATE failed: %v", err)
	}

	if result.RowCount != 1 {
		t.Errorf("expected 1 row updated, got %d", result.RowCount)
	}

	// Verify update
	result, err = db.Execute("SELECT name FROM users WHERE id = 1")
	if err != nil {
		t.Fatalf("SELECT failed: %v", err)
	}

	if len(result.Rows) != 1 || result.Rows[0].Values[0].StrVal != "Alicia" {
		t.Errorf("update not applied correctly")
	}
}

func TestDelete(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE users (id INTEGER, name TEXT)")
	db.Execute("INSERT INTO users VALUES (1, 'Alice')")
	db.Execute("INSERT INTO users VALUES (2, 'Bob')")
	db.Execute("INSERT INTO users VALUES (3, 'Charlie')")

	result, err := db.Execute("DELETE FROM users WHERE id = 2")
	if err != nil {
		t.Fatalf("DELETE failed: %v", err)
	}

	if result.RowCount != 1 {
		t.Errorf("expected 1 row deleted, got %d", result.RowCount)
	}

	// Verify deletion
	result, err = db.Execute("SELECT * FROM users")
	if err != nil {
		t.Fatalf("SELECT failed: %v", err)
	}

	if result.RowCount != 2 {
		t.Errorf("expected 2 rows after delete, got %d", result.RowCount)
	}
}

func TestCreateIndex(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE users (id INTEGER, name TEXT, email TEXT)")
	db.Execute("INSERT INTO users VALUES (1, 'Alice', 'alice@example.com')")
	db.Execute("INSERT INTO users VALUES (2, 'Bob', 'bob@example.com')")

	_, err := db.Execute("CREATE INDEX idx_email ON users (email)")
	if err != nil {
		t.Fatalf("CREATE INDEX failed: %v", err)
	}

	// The index should be used for lookups (though we can't easily verify this externally)
	result, err := db.Execute("SELECT * FROM users WHERE email = 'alice@example.com'")
	if err != nil {
		t.Fatalf("SELECT failed: %v", err)
	}

	if result.RowCount != 1 {
		t.Errorf("expected 1 row, got %d", result.RowCount)
	}
}

func TestDropTable(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE temp (id INTEGER)")

	_, err := db.Execute("DROP TABLE temp")
	if err != nil {
		t.Fatalf("DROP TABLE failed: %v", err)
	}

	tables := db.ListTables()
	if len(tables) != 0 {
		t.Errorf("expected no tables after drop, got %v", tables)
	}
}

func TestTableNotFound(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	_, err := db.Execute("SELECT * FROM nonexistent")
	if err == nil {
		t.Error("expected error for nonexistent table")
	}
}

func TestCheckpoint(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE data (id INTEGER)")
	for i := 0; i < 100; i++ {
		db.Execute(fmt.Sprintf("INSERT INTO data VALUES (%d)", i))
	}

	err := db.Checkpoint()
	if err != nil {
		t.Fatalf("Checkpoint failed: %v", err)
	}

	stats := db.Stats()
	if stats.DiskWrites == 0 {
		t.Error("expected disk writes after checkpoint")
	}
}

func TestTransactions(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE accounts (id INTEGER, balance INTEGER)")
	db.Execute("INSERT INTO accounts VALUES (1, 100)")
	db.Execute("INSERT INTO accounts VALUES (2, 200)")

	// Start transaction
	tx, err := db.BeginTransaction()
	if err != nil {
		t.Fatalf("BeginTransaction failed: %v", err)
	}

	if !tx.IsActive() {
		t.Error("transaction should be active")
	}

	// Commit transaction
	err = db.Commit(tx)
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	if tx.IsActive() {
		t.Error("transaction should not be active after commit")
	}
}

func TestTransactionRollback(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE test (id INTEGER)")

	tx, err := db.BeginTransaction()
	if err != nil {
		t.Fatalf("BeginTransaction failed: %v", err)
	}

	err = db.Rollback(tx)
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}

	if tx.IsActive() {
		t.Error("transaction should not be active after rollback")
	}
}

func TestComplexQuery(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	// Setup tables
	db.Execute("CREATE TABLE employees (id INTEGER, name TEXT, dept_id INTEGER, salary INTEGER)")
	db.Execute("INSERT INTO employees VALUES (1, 'Alice', 1, 50000)")
	db.Execute("INSERT INTO employees VALUES (2, 'Bob', 1, 60000)")
	db.Execute("INSERT INTO employees VALUES (3, 'Charlie', 2, 55000)")
	db.Execute("INSERT INTO employees VALUES (4, 'Diana', 2, 70000)")
	db.Execute("INSERT INTO employees VALUES (5, 'Eve', 1, 45000)")

	// Complex query with multiple conditions
	result, err := db.Execute("SELECT name, salary FROM employees WHERE dept_id = 1 AND salary > 48000 ORDER BY salary DESC")
	if err != nil {
		t.Fatalf("SELECT failed: %v", err)
	}

	if result.RowCount != 2 {
		t.Errorf("expected 2 rows, got %d", result.RowCount)
	}

	// Verify order (Bob 60000, Alice 50000)
	if result.Rows[0].Values[0].StrVal != "Bob" {
		t.Errorf("expected Bob first, got %s", result.Rows[0].Values[0].StrVal)
	}
}

func TestDatabasePersistence(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "microdb-persist-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// Create database and add data
	config := DefaultConfig(tmpDir)
	db1, err := Open(config)
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}

	db1.Execute("CREATE TABLE persist_test (id INTEGER, value TEXT)")
	db1.Execute("INSERT INTO persist_test VALUES (1, 'hello')")
	db1.Execute("INSERT INTO persist_test VALUES (2, 'world')")

	// Checkpoint and close
	db1.Checkpoint()
	db1.Close()

	// Verify files exist
	if _, err := os.Stat(filepath.Join(tmpDir, "data.db")); os.IsNotExist(err) {
		t.Error("data.db should exist")
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "wal.log")); os.IsNotExist(err) {
		t.Error("wal.log should exist")
	}
}

func TestBufferPoolStats(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE stats_test (id INTEGER)")
	for i := 0; i < 50; i++ {
		db.Execute(fmt.Sprintf("INSERT INTO stats_test VALUES (%d)", i))
	}

	// Query multiple times to generate buffer pool activity
	for i := 0; i < 10; i++ {
		db.Execute("SELECT * FROM stats_test")
	}

	stats := db.Stats()

	if stats.BufferPoolHits == 0 && stats.BufferPoolMiss == 0 {
		t.Error("expected some buffer pool activity")
	}

	t.Logf("Buffer Pool Stats: Hits=%d, Misses=%d, HitRatio=%.2f",
		stats.BufferPoolHits, stats.BufferPoolMiss, stats.HitRatio)
}

func TestLargeDataset(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping large dataset test in short mode")
	}

	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE large (id INTEGER, data TEXT)")

	// Insert 1000 rows
	for i := 0; i < 1000; i++ {
		db.Execute(fmt.Sprintf("INSERT INTO large VALUES (%d, 'data-%d')", i, i))
	}

	// Query
	result, err := db.Execute("SELECT * FROM large WHERE id >= 500")
	if err != nil {
		t.Fatalf("SELECT failed: %v", err)
	}

	if result.RowCount != 500 {
		t.Errorf("expected 500 rows, got %d", result.RowCount)
	}
}

func TestConcurrentAccess(t *testing.T) {
	db, cleanup := setupTestDB(t)
	defer cleanup()

	db.Execute("CREATE TABLE concurrent (id INTEGER, counter INTEGER)")
	db.Execute("INSERT INTO concurrent VALUES (1, 0)")

	done := make(chan bool)
	errors := make(chan error, 10)

	// Multiple concurrent readers
	for i := 0; i < 5; i++ {
		go func() {
			for j := 0; j < 100; j++ {
				_, err := db.Execute("SELECT * FROM concurrent")
				if err != nil {
					errors <- err
					return
				}
			}
			done <- true
		}()
	}

	// Wait for all goroutines
	for i := 0; i < 5; i++ {
		select {
		case <-done:
		case err := <-errors:
			t.Errorf("concurrent error: %v", err)
		}
	}
}
