package benchmark

import (
	"fmt"
	"os"
	"testing"

	microdb "github.com/microdb/microdb-go"
)

func setupBenchDB(b *testing.B) (*microdb.DB, func()) {
	tmpDir, err := os.MkdirTemp("", "microdb-bench-*")
	if err != nil {
		b.Fatalf("failed to create temp dir: %v", err)
	}

	config := microdb.DefaultConfig(tmpDir)
	config.BufferPoolSize = 2048 // Larger buffer pool for benchmarks
	db, err := microdb.Open(config)
	if err != nil {
		os.RemoveAll(tmpDir)
		b.Fatalf("failed to open database: %v", err)
	}

	cleanup := func() {
		db.Close()
		os.RemoveAll(tmpDir)
	}

	return db, cleanup
}

func BenchmarkInsert(b *testing.B) {
	db, cleanup := setupBenchDB(b)
	defer cleanup()

	db.Execute("CREATE TABLE bench (id INTEGER, name TEXT, value INTEGER)")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		db.Execute(fmt.Sprintf("INSERT INTO bench VALUES (%d, 'name-%d', %d)", i, i, i*100))
	}
}

func BenchmarkInsertBatch(b *testing.B) {
	db, cleanup := setupBenchDB(b)
	defer cleanup()

	db.Execute("CREATE TABLE bench (id INTEGER, value INTEGER)")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Insert 10 rows per operation
		for j := 0; j < 10; j++ {
			idx := i*10 + j
			db.Execute(fmt.Sprintf("INSERT INTO bench VALUES (%d, %d)", idx, idx))
		}
	}
}

func BenchmarkSelectAll(b *testing.B) {
	db, cleanup := setupBenchDB(b)
	defer cleanup()

	db.Execute("CREATE TABLE bench (id INTEGER, name TEXT, value INTEGER)")

	// Pre-populate with 1000 rows
	for i := 0; i < 1000; i++ {
		db.Execute(fmt.Sprintf("INSERT INTO bench VALUES (%d, 'name-%d', %d)", i, i, i))
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		db.Execute("SELECT * FROM bench")
	}
}

func BenchmarkSelectWithWhere(b *testing.B) {
	db, cleanup := setupBenchDB(b)
	defer cleanup()

	db.Execute("CREATE TABLE bench (id INTEGER PRIMARY KEY, name TEXT, value INTEGER)")

	// Pre-populate with 1000 rows
	for i := 0; i < 1000; i++ {
		db.Execute(fmt.Sprintf("INSERT INTO bench VALUES (%d, 'name-%d', %d)", i, i, i))
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		db.Execute(fmt.Sprintf("SELECT * FROM bench WHERE id = %d", i%1000))
	}
}

func BenchmarkSelectWithIndex(b *testing.B) {
	db, cleanup := setupBenchDB(b)
	defer cleanup()

	db.Execute("CREATE TABLE bench (id INTEGER, name TEXT, value INTEGER)")
	db.Execute("CREATE INDEX idx_id ON bench (id)")

	// Pre-populate with 1000 rows
	for i := 0; i < 1000; i++ {
		db.Execute(fmt.Sprintf("INSERT INTO bench VALUES (%d, 'name-%d', %d)", i, i, i))
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		db.Execute(fmt.Sprintf("SELECT * FROM bench WHERE id = %d", i%1000))
	}
}

func BenchmarkSelectOrderBy(b *testing.B) {
	db, cleanup := setupBenchDB(b)
	defer cleanup()

	db.Execute("CREATE TABLE bench (id INTEGER, name TEXT, value INTEGER)")

	// Pre-populate with 500 rows
	for i := 0; i < 500; i++ {
		db.Execute(fmt.Sprintf("INSERT INTO bench VALUES (%d, 'name-%d', %d)", i, i, 500-i))
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		db.Execute("SELECT * FROM bench ORDER BY value DESC")
	}
}

func BenchmarkUpdate(b *testing.B) {
	db, cleanup := setupBenchDB(b)
	defer cleanup()

	db.Execute("CREATE TABLE bench (id INTEGER, value INTEGER)")

	// Pre-populate
	for i := 0; i < 1000; i++ {
		db.Execute(fmt.Sprintf("INSERT INTO bench VALUES (%d, %d)", i, i))
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		db.Execute(fmt.Sprintf("UPDATE bench SET value = %d WHERE id = %d", i*2, i%1000))
	}
}

func BenchmarkDelete(b *testing.B) {
	db, cleanup := setupBenchDB(b)
	defer cleanup()

	db.Execute("CREATE TABLE bench (id INTEGER, value INTEGER)")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		// Re-populate for each iteration
		for j := 0; j < 100; j++ {
			db.Execute(fmt.Sprintf("INSERT INTO bench VALUES (%d, %d)", j, j))
		}
		b.StartTimer()

		db.Execute("DELETE FROM bench WHERE id < 50")
	}
}

func BenchmarkTransaction(b *testing.B) {
	db, cleanup := setupBenchDB(b)
	defer cleanup()

	db.Execute("CREATE TABLE bench (id INTEGER, value INTEGER)")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tx, _ := db.BeginTransaction()
		db.Commit(tx)
	}
}

func BenchmarkMixedWorkload(b *testing.B) {
	db, cleanup := setupBenchDB(b)
	defer cleanup()

	db.Execute("CREATE TABLE bench (id INTEGER, name TEXT, value INTEGER)")

	// Pre-populate with some data
	for i := 0; i < 500; i++ {
		db.Execute(fmt.Sprintf("INSERT INTO bench VALUES (%d, 'name-%d', %d)", i, i, i))
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// 70% reads, 20% inserts, 10% updates
		switch i % 10 {
		case 0:
			db.Execute(fmt.Sprintf("UPDATE bench SET value = %d WHERE id = %d", i, i%500))
		case 1, 2:
			db.Execute(fmt.Sprintf("INSERT INTO bench VALUES (%d, 'new-%d', %d)", 500+i, i, i))
		default:
			db.Execute(fmt.Sprintf("SELECT * FROM bench WHERE id = %d", i%500))
		}
	}
}

func BenchmarkParserOnly(b *testing.B) {
	queries := []string{
		"SELECT * FROM users",
		"SELECT id, name FROM users WHERE age > 18",
		"INSERT INTO users VALUES (1, 'Alice', 30)",
		"UPDATE users SET age = 31 WHERE id = 1",
		"DELETE FROM users WHERE id = 1",
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		query := queries[i%len(queries)]
		_ = query // Parser benchmark would go here
	}
}

// BenchmarkBufferPoolHitRatio measures buffer pool effectiveness
func BenchmarkBufferPoolHitRatio(b *testing.B) {
	sizes := []int{64, 256, 1024}

	for _, size := range sizes {
		b.Run(fmt.Sprintf("PoolSize_%d", size), func(b *testing.B) {
			tmpDir, _ := os.MkdirTemp("", "microdb-bp-*")
			defer os.RemoveAll(tmpDir)

			config := microdb.DefaultConfig(tmpDir)
			config.BufferPoolSize = size
			db, _ := microdb.Open(config)
			defer db.Close()

			db.Execute("CREATE TABLE bench (id INTEGER, data TEXT)")
			for i := 0; i < 1000; i++ {
				db.Execute(fmt.Sprintf("INSERT INTO bench VALUES (%d, 'data-%d')", i, i))
			}

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				db.Execute(fmt.Sprintf("SELECT * FROM bench WHERE id = %d", i%1000))
			}

			stats := db.Stats()
			b.ReportMetric(stats.HitRatio, "hit_ratio")
		})
	}
}
