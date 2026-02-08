package parser

import (
	"testing"

	"github.com/microdb/microdb-go/query/ast"
)

func TestParseSelect(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{
			"SELECT * FROM users",
			"SELECT * FROM users",
		},
		{
			"SELECT id, name FROM users",
			"SELECT id, name FROM users",
		},
		{
			"SELECT id, name FROM users WHERE id = 1",
			"SELECT id, name FROM users WHERE (id = 1)",
		},
		{
			"SELECT * FROM users WHERE age > 18 AND active = true",
			"SELECT * FROM users WHERE ((age > 18) AND (active = true))",
		},
		{
			"SELECT * FROM users ORDER BY name ASC",
			"SELECT * FROM users ORDER BY name ASC",
		},
		{
			"SELECT * FROM users LIMIT 10",
			"SELECT * FROM users LIMIT 10",
		},
		{
			"SELECT DISTINCT name FROM users",
			"SELECT DISTINCT name FROM users",
		},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}

		sel, ok := stmt.(*ast.SelectStatement)
		if !ok {
			t.Errorf("Parse(%q) expected SelectStatement, got %T", tt.input, stmt)
			continue
		}

		got := sel.String()
		if got != tt.expected {
			t.Errorf("Parse(%q)\n  got:      %q\n  expected: %q", tt.input, got, tt.expected)
		}
	}
}

func TestParseInsert(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{
			"INSERT INTO users VALUES (1, 'Alice')",
			"INSERT INTO users VALUES (1, 'Alice')",
		},
		{
			"INSERT INTO users (id, name) VALUES (1, 'Bob')",
			"INSERT INTO users (id, name) VALUES (1, 'Bob')",
		},
		{
			"INSERT INTO users VALUES (1, 'A'), (2, 'B')",
			"INSERT INTO users VALUES (1, 'A'), (2, 'B')",
		},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}

		ins, ok := stmt.(*ast.InsertStatement)
		if !ok {
			t.Errorf("Parse(%q) expected InsertStatement, got %T", tt.input, stmt)
			continue
		}

		got := ins.String()
		if got != tt.expected {
			t.Errorf("Parse(%q)\n  got:      %q\n  expected: %q", tt.input, got, tt.expected)
		}
	}
}

func TestParseUpdate(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{
			"UPDATE users SET name = 'Bob'",
			"UPDATE users SET name = 'Bob'",
		},
		{
			"UPDATE users SET name = 'Bob', age = 30 WHERE id = 1",
			"UPDATE users SET name = 'Bob', age = 30 WHERE (id = 1)",
		},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}

		upd, ok := stmt.(*ast.UpdateStatement)
		if !ok {
			t.Errorf("Parse(%q) expected UpdateStatement, got %T", tt.input, stmt)
			continue
		}

		got := upd.String()
		if got != tt.expected {
			t.Errorf("Parse(%q)\n  got:      %q\n  expected: %q", tt.input, got, tt.expected)
		}
	}
}

func TestParseDelete(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{
			"DELETE FROM users",
			"DELETE FROM users",
		},
		{
			"DELETE FROM users WHERE id = 1",
			"DELETE FROM users WHERE (id = 1)",
		},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}

		del, ok := stmt.(*ast.DeleteStatement)
		if !ok {
			t.Errorf("Parse(%q) expected DeleteStatement, got %T", tt.input, stmt)
			continue
		}

		got := del.String()
		if got != tt.expected {
			t.Errorf("Parse(%q)\n  got:      %q\n  expected: %q", tt.input, got, tt.expected)
		}
	}
}

func TestParseCreateTable(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{
			"CREATE TABLE users (id INTEGER, name TEXT)",
			"CREATE TABLE users (id INTEGER, name TEXT)",
		},
		{
			"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT NOT NULL)",
			"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT NOT NULL)",
		},
		{
			"CREATE TABLE IF NOT EXISTS users (id INTEGER)",
			"CREATE TABLE IF NOT EXISTS users (id INTEGER)",
		},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}

		create, ok := stmt.(*ast.CreateTableStatement)
		if !ok {
			t.Errorf("Parse(%q) expected CreateTableStatement, got %T", tt.input, stmt)
			continue
		}

		got := create.String()
		if got != tt.expected {
			t.Errorf("Parse(%q)\n  got:      %q\n  expected: %q", tt.input, got, tt.expected)
		}
	}
}

func TestParseCreateIndex(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{
			"CREATE INDEX idx_name ON users (name)",
			"CREATE INDEX idx_name ON users (name)",
		},
		{
			"CREATE UNIQUE INDEX idx_email ON users (email)",
			"CREATE UNIQUE INDEX idx_email ON users (email)",
		},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}

		create, ok := stmt.(*ast.CreateIndexStatement)
		if !ok {
			t.Errorf("Parse(%q) expected CreateIndexStatement, got %T", tt.input, stmt)
			continue
		}

		got := create.String()
		if got != tt.expected {
			t.Errorf("Parse(%q)\n  got:      %q\n  expected: %q", tt.input, got, tt.expected)
		}
	}
}

func TestParseExpressions(t *testing.T) {
	tests := []struct {
		input string
		where string
	}{
		{"SELECT * FROM t WHERE a = 1", "(a = 1)"},
		{"SELECT * FROM t WHERE a != 1", "(a != 1)"},
		{"SELECT * FROM t WHERE a < 10", "(a < 10)"},
		{"SELECT * FROM t WHERE a <= 10", "(a <= 10)"},
		{"SELECT * FROM t WHERE a > 10", "(a > 10)"},
		{"SELECT * FROM t WHERE a >= 10", "(a >= 10)"},
		{"SELECT * FROM t WHERE a = 1 AND b = 2", "((a = 1) AND (b = 2))"},
		{"SELECT * FROM t WHERE a = 1 OR b = 2", "((a = 1) OR (b = 2))"},
		{"SELECT * FROM t WHERE NOT a = 1", "(NOT (a = 1))"},
		{"SELECT * FROM t WHERE a BETWEEN 1 AND 10", "a BETWEEN 1 AND 10"},
		{"SELECT * FROM t WHERE a IS NULL", "a IS NULL"},
		{"SELECT * FROM t WHERE a IS NOT NULL", "a IS NOT NULL"},
		{"SELECT * FROM t WHERE a IN (1, 2, 3)", "(a IN (1, 2, 3))"},
		{"SELECT * FROM t WHERE name LIKE 'A%'", "(name LIKE 'A%')"},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}

		sel := stmt.(*ast.SelectStatement)
		if sel.Where == nil {
			t.Errorf("Parse(%q) WHERE clause is nil", tt.input)
			continue
		}

		got := sel.Where.String()
		if got != tt.where {
			t.Errorf("Parse(%q) WHERE\n  got:      %q\n  expected: %q", tt.input, got, tt.where)
		}
	}
}

func TestParseJoin(t *testing.T) {
	input := "SELECT * FROM users JOIN orders ON users.id = orders.user_id"
	p := NewParser(input)
	stmt, err := p.Parse()
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	sel := stmt.(*ast.SelectStatement)
	if len(sel.Joins) != 1 {
		t.Fatalf("expected 1 join, got %d", len(sel.Joins))
	}

	join := sel.Joins[0]
	if join.Type != ast.JoinInner {
		t.Errorf("expected INNER join, got %v", join.Type)
	}
	if join.Table.Name != "orders" {
		t.Errorf("expected join table 'orders', got %q", join.Table.Name)
	}
}

func TestParseFunctionCall(t *testing.T) {
	input := "SELECT COUNT(*), UPPER(name) FROM users"
	p := NewParser(input)
	stmt, err := p.Parse()
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	sel := stmt.(*ast.SelectStatement)
	if len(sel.Columns) != 2 {
		t.Fatalf("expected 2 columns, got %d", len(sel.Columns))
	}

	// First column: COUNT(*)
	fn1, ok := sel.Columns[0].Expr.(*ast.FunctionCall)
	if !ok {
		t.Errorf("expected FunctionCall for first column")
	} else if fn1.Name != "COUNT" {
		t.Errorf("expected COUNT, got %q", fn1.Name)
	}

	// Second column: UPPER(name)
	fn2, ok := sel.Columns[1].Expr.(*ast.FunctionCall)
	if !ok {
		t.Errorf("expected FunctionCall for second column")
	} else if fn2.Name != "UPPER" {
		t.Errorf("expected UPPER, got %q", fn2.Name)
	}
}

func TestLexer(t *testing.T) {
	input := "SELECT id, name FROM users WHERE id = 123 AND name = 'Alice'"
	l := NewLexer(input)

	expected := []struct {
		tokenType TokenType
		literal   string
	}{
		{TokenSelect, "SELECT"},
		{TokenIdent, "id"},
		{TokenComma, ","},
		{TokenIdent, "name"},
		{TokenFrom, "FROM"},
		{TokenIdent, "users"},
		{TokenWhere, "WHERE"},
		{TokenIdent, "id"},
		{TokenEq, "="},
		{TokenNumber, "123"},
		{TokenAnd, "AND"},
		{TokenIdent, "name"},
		{TokenEq, "="},
		{TokenString, "Alice"},
		{TokenEOF, ""},
	}

	for i, exp := range expected {
		tok := l.NextToken()
		if tok.Type != exp.tokenType {
			t.Errorf("token %d: expected type %v, got %v", i, exp.tokenType, tok.Type)
		}
		if tok.Literal != exp.literal {
			t.Errorf("token %d: expected literal %q, got %q", i, exp.literal, tok.Literal)
		}
	}
}
