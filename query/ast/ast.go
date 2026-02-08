// Package ast defines the Abstract Syntax Tree for SQL queries.
package ast

import (
	"fmt"
	"strings"

	"github.com/microdb/microdb-go/internal/types"
)

// Statement represents a SQL statement.
type Statement interface {
	statementNode()
	String() string
}

// Expression represents a SQL expression.
type Expression interface {
	expressionNode()
	String() string
}

// SelectStatement represents a SELECT query.
type SelectStatement struct {
	Columns   []SelectColumn
	From      *TableRef
	Where     Expression
	OrderBy   []OrderByColumn
	Limit     *int
	Distinct  bool
	Joins     []JoinClause
}

func (s *SelectStatement) statementNode() {}
func (s *SelectStatement) String() string {
	var sb strings.Builder
	sb.WriteString("SELECT ")
	if s.Distinct {
		sb.WriteString("DISTINCT ")
	}

	cols := make([]string, len(s.Columns))
	for i, c := range s.Columns {
		cols[i] = c.String()
	}
	sb.WriteString(strings.Join(cols, ", "))

	if s.From != nil {
		sb.WriteString(" FROM ")
		sb.WriteString(s.From.String())
	}

	for _, j := range s.Joins {
		sb.WriteString(" ")
		sb.WriteString(j.String())
	}

	if s.Where != nil {
		sb.WriteString(" WHERE ")
		sb.WriteString(s.Where.String())
	}

	if len(s.OrderBy) > 0 {
		sb.WriteString(" ORDER BY ")
		orders := make([]string, len(s.OrderBy))
		for i, o := range s.OrderBy {
			orders[i] = o.String()
		}
		sb.WriteString(strings.Join(orders, ", "))
	}

	if s.Limit != nil {
		sb.WriteString(fmt.Sprintf(" LIMIT %d", *s.Limit))
	}

	return sb.String()
}

// InsertStatement represents an INSERT query.
type InsertStatement struct {
	Table   string
	Columns []string
	Values  [][]Expression
}

func (s *InsertStatement) statementNode() {}
func (s *InsertStatement) String() string {
	var sb strings.Builder
	sb.WriteString("INSERT INTO ")
	sb.WriteString(s.Table)

	if len(s.Columns) > 0 {
		sb.WriteString(" (")
		sb.WriteString(strings.Join(s.Columns, ", "))
		sb.WriteString(")")
	}

	sb.WriteString(" VALUES ")
	for i, row := range s.Values {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("(")
		vals := make([]string, len(row))
		for j, v := range row {
			vals[j] = v.String()
		}
		sb.WriteString(strings.Join(vals, ", "))
		sb.WriteString(")")
	}

	return sb.String()
}

// UpdateStatement represents an UPDATE query.
type UpdateStatement struct {
	Table       string
	Assignments []Assignment
	Where       Expression
}

func (s *UpdateStatement) statementNode() {}
func (s *UpdateStatement) String() string {
	var sb strings.Builder
	sb.WriteString("UPDATE ")
	sb.WriteString(s.Table)
	sb.WriteString(" SET ")

	assigns := make([]string, len(s.Assignments))
	for i, a := range s.Assignments {
		assigns[i] = a.String()
	}
	sb.WriteString(strings.Join(assigns, ", "))

	if s.Where != nil {
		sb.WriteString(" WHERE ")
		sb.WriteString(s.Where.String())
	}

	return sb.String()
}

// DeleteStatement represents a DELETE query.
type DeleteStatement struct {
	Table string
	Where Expression
}

func (s *DeleteStatement) statementNode() {}
func (s *DeleteStatement) String() string {
	var sb strings.Builder
	sb.WriteString("DELETE FROM ")
	sb.WriteString(s.Table)

	if s.Where != nil {
		sb.WriteString(" WHERE ")
		sb.WriteString(s.Where.String())
	}

	return sb.String()
}

// CreateTableStatement represents a CREATE TABLE statement.
type CreateTableStatement struct {
	Table        string
	Columns      []ColumnDef
	IfNotExists  bool
	PrimaryKey   []string
}

func (s *CreateTableStatement) statementNode() {}
func (s *CreateTableStatement) String() string {
	var sb strings.Builder
	sb.WriteString("CREATE TABLE ")
	if s.IfNotExists {
		sb.WriteString("IF NOT EXISTS ")
	}
	sb.WriteString(s.Table)
	sb.WriteString(" (")

	defs := make([]string, len(s.Columns))
	for i, c := range s.Columns {
		defs[i] = c.String()
	}
	sb.WriteString(strings.Join(defs, ", "))

	if len(s.PrimaryKey) > 0 {
		sb.WriteString(", PRIMARY KEY (")
		sb.WriteString(strings.Join(s.PrimaryKey, ", "))
		sb.WriteString(")")
	}

	sb.WriteString(")")
	return sb.String()
}

// DropTableStatement represents a DROP TABLE statement.
type DropTableStatement struct {
	Table    string
	IfExists bool
}

func (s *DropTableStatement) statementNode() {}
func (s *DropTableStatement) String() string {
	var sb strings.Builder
	sb.WriteString("DROP TABLE ")
	if s.IfExists {
		sb.WriteString("IF EXISTS ")
	}
	sb.WriteString(s.Table)
	return sb.String()
}

// CreateIndexStatement represents a CREATE INDEX statement.
type CreateIndexStatement struct {
	IndexName   string
	Table       string
	Columns     []string
	Unique      bool
	IfNotExists bool
}

func (s *CreateIndexStatement) statementNode() {}
func (s *CreateIndexStatement) String() string {
	var sb strings.Builder
	sb.WriteString("CREATE ")
	if s.Unique {
		sb.WriteString("UNIQUE ")
	}
	sb.WriteString("INDEX ")
	if s.IfNotExists {
		sb.WriteString("IF NOT EXISTS ")
	}
	sb.WriteString(s.IndexName)
	sb.WriteString(" ON ")
	sb.WriteString(s.Table)
	sb.WriteString(" (")
	sb.WriteString(strings.Join(s.Columns, ", "))
	sb.WriteString(")")
	return sb.String()
}

// SelectColumn represents a column in SELECT.
type SelectColumn struct {
	Expr  Expression
	Alias string
	Star  bool
}

func (c *SelectColumn) String() string {
	if c.Star {
		return "*"
	}
	if c.Alias != "" {
		return fmt.Sprintf("%s AS %s", c.Expr.String(), c.Alias)
	}
	return c.Expr.String()
}

// TableRef represents a table reference.
type TableRef struct {
	Name  string
	Alias string
}

func (t *TableRef) String() string {
	if t.Alias != "" {
		return fmt.Sprintf("%s AS %s", t.Name, t.Alias)
	}
	return t.Name
}

// JoinClause represents a JOIN clause.
type JoinClause struct {
	Type      JoinType
	Table     *TableRef
	Condition Expression
}

type JoinType int

const (
	JoinInner JoinType = iota
	JoinLeft
	JoinRight
	JoinFull
)

func (j *JoinClause) String() string {
	var joinType string
	switch j.Type {
	case JoinInner:
		joinType = "INNER JOIN"
	case JoinLeft:
		joinType = "LEFT JOIN"
	case JoinRight:
		joinType = "RIGHT JOIN"
	case JoinFull:
		joinType = "FULL JOIN"
	}
	return fmt.Sprintf("%s %s ON %s", joinType, j.Table.String(), j.Condition.String())
}

// OrderByColumn represents an ORDER BY column.
type OrderByColumn struct {
	Expr Expression
	Desc bool
}

func (o *OrderByColumn) String() string {
	if o.Desc {
		return o.Expr.String() + " DESC"
	}
	return o.Expr.String() + " ASC"
}

// Assignment represents a column assignment in UPDATE.
type Assignment struct {
	Column string
	Value  Expression
}

func (a *Assignment) String() string {
	return fmt.Sprintf("%s = %s", a.Column, a.Value.String())
}

// ColumnDef represents a column definition in CREATE TABLE.
type ColumnDef struct {
	Name       string
	Type       types.ValueType
	NotNull    bool
	PrimaryKey bool
	Default    Expression
}

func (c *ColumnDef) String() string {
	var sb strings.Builder
	sb.WriteString(c.Name)
	sb.WriteString(" ")

	switch c.Type {
	case types.TypeInt:
		sb.WriteString("INTEGER")
	case types.TypeString:
		sb.WriteString("TEXT")
	case types.TypeBool:
		sb.WriteString("BOOLEAN")
	default:
		sb.WriteString("UNKNOWN")
	}

	if c.NotNull {
		sb.WriteString(" NOT NULL")
	}
	if c.PrimaryKey {
		sb.WriteString(" PRIMARY KEY")
	}
	if c.Default != nil {
		sb.WriteString(" DEFAULT ")
		sb.WriteString(c.Default.String())
	}

	return sb.String()
}

// Expression types

// ColumnRef represents a column reference.
type ColumnRef struct {
	Table  string
	Column string
}

func (c *ColumnRef) expressionNode() {}
func (c *ColumnRef) String() string {
	if c.Table != "" {
		return fmt.Sprintf("%s.%s", c.Table, c.Column)
	}
	return c.Column
}

// Literal represents a literal value.
type Literal struct {
	Value types.Value
}

func (l *Literal) expressionNode() {}
func (l *Literal) String() string {
	if l.Value.Type == types.TypeString {
		return fmt.Sprintf("'%s'", l.Value.StrVal)
	}
	return l.Value.String()
}

// BinaryExpr represents a binary expression.
type BinaryExpr struct {
	Left  Expression
	Op    BinaryOp
	Right Expression
}

type BinaryOp int

const (
	OpEq BinaryOp = iota
	OpNeq
	OpLt
	OpLte
	OpGt
	OpGte
	OpAnd
	OpOr
	OpAdd
	OpSub
	OpMul
	OpDiv
	OpLike
	OpIn
	OpBetween
	OpIsNull
	OpIsNotNull
)

func (b *BinaryExpr) expressionNode() {}
func (b *BinaryExpr) String() string {
	var op string
	switch b.Op {
	case OpEq:
		op = "="
	case OpNeq:
		op = "!="
	case OpLt:
		op = "<"
	case OpLte:
		op = "<="
	case OpGt:
		op = ">"
	case OpGte:
		op = ">="
	case OpAnd:
		op = "AND"
	case OpOr:
		op = "OR"
	case OpAdd:
		op = "+"
	case OpSub:
		op = "-"
	case OpMul:
		op = "*"
	case OpDiv:
		op = "/"
	case OpLike:
		op = "LIKE"
	case OpIn:
		op = "IN"
	case OpIsNull:
		return fmt.Sprintf("%s IS NULL", b.Left.String())
	case OpIsNotNull:
		return fmt.Sprintf("%s IS NOT NULL", b.Left.String())
	default:
		op = "?"
	}
	return fmt.Sprintf("(%s %s %s)", b.Left.String(), op, b.Right.String())
}

// UnaryExpr represents a unary expression.
type UnaryExpr struct {
	Op   UnaryOp
	Expr Expression
}

type UnaryOp int

const (
	OpNot UnaryOp = iota
	OpNegate
)

func (u *UnaryExpr) expressionNode() {}
func (u *UnaryExpr) String() string {
	switch u.Op {
	case OpNot:
		return fmt.Sprintf("(NOT %s)", u.Expr.String())
	case OpNegate:
		return fmt.Sprintf("(-%s)", u.Expr.String())
	}
	return u.Expr.String()
}

// FunctionCall represents a function call.
type FunctionCall struct {
	Name string
	Args []Expression
}

func (f *FunctionCall) expressionNode() {}
func (f *FunctionCall) String() string {
	args := make([]string, len(f.Args))
	for i, a := range f.Args {
		args[i] = a.String()
	}
	return fmt.Sprintf("%s(%s)", f.Name, strings.Join(args, ", "))
}

// ListExpr represents a list of expressions (for IN clause).
type ListExpr struct {
	Values []Expression
}

func (l *ListExpr) expressionNode() {}
func (l *ListExpr) String() string {
	vals := make([]string, len(l.Values))
	for i, v := range l.Values {
		vals[i] = v.String()
	}
	return fmt.Sprintf("(%s)", strings.Join(vals, ", "))
}

// BetweenExpr represents a BETWEEN expression.
type BetweenExpr struct {
	Expr Expression
	Low  Expression
	High Expression
	Not  bool
}

func (b *BetweenExpr) expressionNode() {}
func (b *BetweenExpr) String() string {
	if b.Not {
		return fmt.Sprintf("%s NOT BETWEEN %s AND %s", b.Expr.String(), b.Low.String(), b.High.String())
	}
	return fmt.Sprintf("%s BETWEEN %s AND %s", b.Expr.String(), b.Low.String(), b.High.String())
}
