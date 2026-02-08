// Command microdb provides a simple CLI for MicroDB.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"

	microdb "github.com/microdb/microdb-go"
	"github.com/microdb/microdb-go/query/executor"
)

func main() {
	dataDir := flag.String("data", "./microdb_data", "Data directory")
	flag.Parse()

	fmt.Println("MicroDB - A Database Engine from Scratch")
	fmt.Println("========================================")

	config := microdb.DefaultConfig(*dataDir)
	db, err := microdb.Open(config)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to open database: %v\n", err)
		os.Exit(1)
	}
	defer db.Close()

	fmt.Printf("Data directory: %s\n", *dataDir)
	fmt.Println("Type SQL commands or special commands:")
	fmt.Println("  .tables  - List all tables")
	fmt.Println("  .stats   - Show database statistics")
	fmt.Println("  .help    - Show this help")
	fmt.Println("  .quit    - Exit")
	fmt.Println()

	scanner := bufio.NewScanner(os.Stdin)
	fmt.Print("microdb> ")

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			fmt.Print("microdb> ")
			continue
		}

		// Handle special commands
		if strings.HasPrefix(line, ".") {
			handleSpecialCommand(db, line)
			fmt.Print("microdb> ")
			continue
		}

		// Execute SQL
		result, err := db.Execute(line)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			fmt.Print("microdb> ")
			continue
		}

		// Print results
		if result.Message != "" {
			fmt.Println(result.Message)
		} else if len(result.Rows) > 0 {
			printResults(result)
		}

		fmt.Print("microdb> ")
	}

	fmt.Println("\nGoodbye!")
}

func handleSpecialCommand(db *microdb.DB, cmd string) {
	switch strings.ToLower(cmd) {
	case ".tables":
		tables := db.ListTables()
		if len(tables) == 0 {
			fmt.Println("No tables")
		} else {
			fmt.Println("Tables:")
			for _, t := range tables {
				fmt.Printf("  %s\n", t)
			}
		}

	case ".stats":
		stats := db.Stats()
		fmt.Println("Database Statistics:")
		fmt.Printf("  Buffer Pool Size:   %d pages\n", stats.BufferPoolSize)
		fmt.Printf("  Buffer Pool Hits:   %d\n", stats.BufferPoolHits)
		fmt.Printf("  Buffer Pool Misses: %d\n", stats.BufferPoolMiss)
		fmt.Printf("  Hit Ratio:          %.2f%%\n", stats.HitRatio*100)
		fmt.Printf("  Disk Reads:         %d\n", stats.DiskReads)
		fmt.Printf("  Disk Writes:        %d\n", stats.DiskWrites)
		fmt.Printf("  Active Transactions: %d\n", stats.ActiveTxns)
		fmt.Printf("  WAL Current LSN:    %d\n", stats.WALCurrentLSN)
		fmt.Printf("  File Size:          %d bytes\n", stats.FileSize)

	case ".help":
		fmt.Println("Special commands:")
		fmt.Println("  .tables  - List all tables")
		fmt.Println("  .stats   - Show database statistics")
		fmt.Println("  .help    - Show this help")
		fmt.Println("  .quit    - Exit")
		fmt.Println()
		fmt.Println("SQL commands:")
		fmt.Println("  CREATE TABLE name (col1 TYPE, col2 TYPE, ...)")
		fmt.Println("  DROP TABLE name")
		fmt.Println("  CREATE INDEX name ON table (col)")
		fmt.Println("  INSERT INTO table VALUES (val1, val2, ...)")
		fmt.Println("  SELECT cols FROM table [WHERE cond] [ORDER BY col] [LIMIT n]")
		fmt.Println("  UPDATE table SET col = val [WHERE cond]")
		fmt.Println("  DELETE FROM table [WHERE cond]")
		fmt.Println()
		fmt.Println("Supported types: INTEGER, TEXT, BOOLEAN")

	case ".quit", ".exit", ".q":
		os.Exit(0)

	default:
		fmt.Printf("Unknown command: %s\n", cmd)
	}
}

func printResults(result *executor.QueryResult) {
	// Calculate column widths
	widths := make([]int, len(result.Columns))
	for i, col := range result.Columns {
		widths[i] = len(col)
	}
	for _, row := range result.Rows {
		for i, val := range row.Values {
			w := len(val.String())
			if w > widths[i] {
				widths[i] = w
			}
		}
	}

	// Print header
	for i, col := range result.Columns {
		fmt.Printf("%-*s", widths[i]+2, col)
	}
	fmt.Println()

	// Print separator
	for _, w := range widths {
		fmt.Print(strings.Repeat("-", w+2))
	}
	fmt.Println()

	// Print rows
	for _, row := range result.Rows {
		for i, val := range row.Values {
			fmt.Printf("%-*s", widths[i]+2, val.String())
		}
		fmt.Println()
	}

	fmt.Printf("(%d rows)\n", result.RowCount)
}
