// Package executor implements the query executor for MicroDB.
package executor

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/microdb/microdb-go/index/btree"
	"github.com/microdb/microdb-go/internal/types"
	"github.com/microdb/microdb-go/query/ast"
	"github.com/microdb/microdb-go/storage/buffer"
	"github.com/microdb/microdb-go/storage/page"
)

var (
	ErrTableNotFound   = errors.New("table not found")
	ErrTableExists     = errors.New("table already exists")
	ErrColumnNotFound  = errors.New("column not found")
	ErrTypeMismatch    = errors.New("type mismatch")
	ErrInvalidQuery    = errors.New("invalid query")
	ErrConstraint      = errors.New("constraint violation")
)

// Executor executes SQL statements.
type Executor struct {
	bufferPool *buffer.BufferPool
	catalog    *Catalog
}

// Catalog stores table metadata.
type Catalog struct {
	tables  map[string]*TableInfo
	indexes map[string]*IndexInfo
}

// TableInfo stores information about a table.
type TableInfo struct {
	Schema      *types.Schema
	FirstPageID types.PageID
	RowCount    int64
}

// IndexInfo stores information about an index.
type IndexInfo struct {
	Name      string
	TableName string
	Columns   []string
	Unique    bool
	BTree     *btree.BTree
}

// QueryResult represents the result of a query.
type QueryResult struct {
	Columns  []string
	Rows     []types.Row
	RowCount int64
	Message  string
}

// NewExecutor creates a new executor.
func NewExecutor(bufferPool *buffer.BufferPool) *Executor {
	return &Executor{
		bufferPool: bufferPool,
		catalog: &Catalog{
			tables:  make(map[string]*TableInfo),
			indexes: make(map[string]*IndexInfo),
		},
	}
}

// Execute executes a statement.
func (e *Executor) Execute(stmt ast.Statement) (*QueryResult, error) {
	switch s := stmt.(type) {
	case *ast.SelectStatement:
		return e.executeSelect(s)
	case *ast.InsertStatement:
		return e.executeInsert(s)
	case *ast.UpdateStatement:
		return e.executeUpdate(s)
	case *ast.DeleteStatement:
		return e.executeDelete(s)
	case *ast.CreateTableStatement:
		return e.executeCreateTable(s)
	case *ast.DropTableStatement:
		return e.executeDropTable(s)
	case *ast.CreateIndexStatement:
		return e.executeCreateIndex(s)
	default:
		return nil, ErrInvalidQuery
	}
}

// executeCreateTable creates a new table.
func (e *Executor) executeCreateTable(stmt *ast.CreateTableStatement) (*QueryResult, error) {
	if _, exists := e.catalog.tables[stmt.Table]; exists {
		if stmt.IfNotExists {
			return &QueryResult{Message: fmt.Sprintf("Table %s already exists", stmt.Table)}, nil
		}
		return nil, ErrTableExists
	}

	// Create schema
	schema := &types.Schema{
		TableName: stmt.Table,
		Columns:   make([]types.Column, len(stmt.Columns)),
	}

	for i, col := range stmt.Columns {
		schema.Columns[i] = types.Column{
			Name:     col.Name,
			Type:     col.Type,
			Nullable: !col.NotNull,
			PK:       col.PrimaryKey,
		}
	}

	// Mark primary key columns
	for _, pkCol := range stmt.PrimaryKey {
		for i := range schema.Columns {
			if schema.Columns[i].Name == pkCol {
				schema.Columns[i].PK = true
			}
		}
	}

	// Allocate first page for table
	pg, err := e.bufferPool.NewPage(page.PageTypeData)
	if err != nil {
		return nil, err
	}
	pageID := pg.GetPageID()
	e.bufferPool.UnpinPage(pageID, true)

	// Store table info
	e.catalog.tables[stmt.Table] = &TableInfo{
		Schema:      schema,
		FirstPageID: pageID,
		RowCount:    0,
	}

	// Create index for primary key if specified
	var pkCols []string
	for _, col := range schema.Columns {
		if col.PK {
			pkCols = append(pkCols, col.Name)
		}
	}

	if len(pkCols) > 0 {
		indexName := fmt.Sprintf("%s_pk", stmt.Table)
		bt, err := btree.NewBTree(indexName, schema.Columns[schema.GetColumnIndex(pkCols[0])].Type, e.bufferPool)
		if err != nil {
			return nil, err
		}
		e.catalog.indexes[indexName] = &IndexInfo{
			Name:      indexName,
			TableName: stmt.Table,
			Columns:   pkCols,
			Unique:    true,
			BTree:     bt,
		}
	}

	return &QueryResult{Message: fmt.Sprintf("Table %s created", stmt.Table)}, nil
}

// executeDropTable drops a table.
func (e *Executor) executeDropTable(stmt *ast.DropTableStatement) (*QueryResult, error) {
	if _, exists := e.catalog.tables[stmt.Table]; !exists {
		if stmt.IfExists {
			return &QueryResult{Message: fmt.Sprintf("Table %s does not exist", stmt.Table)}, nil
		}
		return nil, ErrTableNotFound
	}

	// Remove indexes
	for name, idx := range e.catalog.indexes {
		if idx.TableName == stmt.Table {
			delete(e.catalog.indexes, name)
		}
	}

	// Remove table
	delete(e.catalog.tables, stmt.Table)

	return &QueryResult{Message: fmt.Sprintf("Table %s dropped", stmt.Table)}, nil
}

// executeCreateIndex creates an index.
func (e *Executor) executeCreateIndex(stmt *ast.CreateIndexStatement) (*QueryResult, error) {
	table, exists := e.catalog.tables[stmt.Table]
	if !exists {
		return nil, ErrTableNotFound
	}

	if _, exists := e.catalog.indexes[stmt.IndexName]; exists {
		if stmt.IfNotExists {
			return &QueryResult{Message: fmt.Sprintf("Index %s already exists", stmt.IndexName)}, nil
		}
		return nil, errors.New("index already exists")
	}

	// Verify columns exist
	for _, col := range stmt.Columns {
		if table.Schema.GetColumnIndex(col) < 0 {
			return nil, ErrColumnNotFound
		}
	}

	// Create B+ Tree for index
	keyType := table.Schema.Columns[table.Schema.GetColumnIndex(stmt.Columns[0])].Type
	bt, err := btree.NewBTree(stmt.IndexName, keyType, e.bufferPool)
	if err != nil {
		return nil, err
	}

	e.catalog.indexes[stmt.IndexName] = &IndexInfo{
		Name:      stmt.IndexName,
		TableName: stmt.Table,
		Columns:   stmt.Columns,
		Unique:    stmt.Unique,
		BTree:     bt,
	}

	// Index existing rows
	rows, err := e.scanTable(stmt.Table)
	if err != nil {
		return nil, err
	}

	colIdx := table.Schema.GetColumnIndex(stmt.Columns[0])
	for _, rowData := range rows {
		row := e.deserializeRow(rowData.data, table.Schema)
		if len(row.Values) > colIdx {
			bt.Insert(row.Values[colIdx], rowData.rid)
		}
	}

	return &QueryResult{Message: fmt.Sprintf("Index %s created", stmt.IndexName)}, nil
}

// executeInsert inserts rows into a table.
func (e *Executor) executeInsert(stmt *ast.InsertStatement) (*QueryResult, error) {
	table, exists := e.catalog.tables[stmt.Table]
	if !exists {
		return nil, ErrTableNotFound
	}

	// Determine column order
	var colOrder []int
	if len(stmt.Columns) > 0 {
		colOrder = make([]int, len(stmt.Columns))
		for i, colName := range stmt.Columns {
			idx := table.Schema.GetColumnIndex(colName)
			if idx < 0 {
				return nil, ErrColumnNotFound
			}
			colOrder[i] = idx
		}
	} else {
		colOrder = make([]int, len(table.Schema.Columns))
		for i := range colOrder {
			colOrder[i] = i
		}
	}

	var inserted int64
	for _, valueRow := range stmt.Values {
		// Build row with values in schema order
		row := types.Row{Values: make([]types.Value, len(table.Schema.Columns))}

		// Initialize with nulls
		for i := range row.Values {
			row.Values[i] = types.NewNullValue()
		}

		// Set provided values
		for i, expr := range valueRow {
			if i >= len(colOrder) {
				break
			}
			val, err := e.evaluateExpr(expr, nil, nil)
			if err != nil {
				return nil, err
			}
			row.Values[colOrder[i]] = val
		}

		// Serialize and insert row
		rowData := e.serializeRow(&row)

		// Find page with space
		pageID := table.FirstPageID
		var rid types.RecordID
		var insertErr error

		for {
			pg, err := e.bufferPool.FetchPage(pageID)
			if err != nil {
				return nil, err
			}

			slotID, err := pg.InsertRecord(rowData)
			if err == nil {
				rid = types.RecordID{PageID: pageID, SlotID: slotID}
				e.bufferPool.UnpinPage(pageID, true)
				break
			}

			// Page full, need to allocate new page
			e.bufferPool.UnpinPage(pageID, false)

			newPage, err := e.bufferPool.NewPage(page.PageTypeData)
			if err != nil {
				insertErr = err
				break
			}

			slotID, err = newPage.InsertRecord(rowData)
			if err != nil {
				insertErr = err
				e.bufferPool.UnpinPage(newPage.GetPageID(), false)
				break
			}

			rid = types.RecordID{PageID: newPage.GetPageID(), SlotID: slotID}
			e.bufferPool.UnpinPage(newPage.GetPageID(), true)
			break
		}

		if insertErr != nil {
			return nil, insertErr
		}

		// Update indexes
		for _, idx := range e.catalog.indexes {
			if idx.TableName == stmt.Table {
				colIdx := table.Schema.GetColumnIndex(idx.Columns[0])
				if colIdx >= 0 && colIdx < len(row.Values) {
					idx.BTree.Insert(row.Values[colIdx], rid)
				}
			}
		}

		table.RowCount++
		inserted++
	}

	return &QueryResult{
		Message:  fmt.Sprintf("Inserted %d row(s)", inserted),
		RowCount: inserted,
	}, nil
}

type rowWithRID struct {
	data []byte
	rid  types.RecordID
}

// scanTable scans all rows in a table.
func (e *Executor) scanTable(tableName string) ([]rowWithRID, error) {
	table, exists := e.catalog.tables[tableName]
	if !exists {
		return nil, ErrTableNotFound
	}

	var rows []rowWithRID

	// Simple sequential scan through pages
	// In a real implementation, we'd track all pages belonging to a table
	pageID := table.FirstPageID
	visitedPages := make(map[types.PageID]bool)

	for pageID != types.InvalidPageID && !visitedPages[pageID] {
		visitedPages[pageID] = true

		pg, err := e.bufferPool.FetchPage(pageID)
		if err != nil {
			break
		}

		pg.IterateRecords(func(slotID types.SlotID, record []byte) bool {
			recordCopy := make([]byte, len(record))
			copy(recordCopy, record)
			rows = append(rows, rowWithRID{
				data: recordCopy,
				rid:  types.RecordID{PageID: pageID, SlotID: slotID},
			})
			return true
		})

		e.bufferPool.UnpinPage(pageID, false)

		// Move to next page - simplified approach
		pageID++
	}

	return rows, nil
}

// executeSelect executes a SELECT query.
func (e *Executor) executeSelect(stmt *ast.SelectStatement) (*QueryResult, error) {
	if stmt.From == nil {
		return nil, ErrInvalidQuery
	}

	table, exists := e.catalog.tables[stmt.From.Name]
	if !exists {
		return nil, ErrTableNotFound
	}

	// Get all rows (use index if possible)
	var rows []rowWithRID
	var err error

	// Check if we can use an index for WHERE clause
	if idx := e.findUsableIndex(stmt.Where, stmt.From.Name); idx != nil {
		rows, err = e.indexScan(idx, stmt.Where, table)
	} else {
		rows, err = e.scanTable(stmt.From.Name)
	}
	if err != nil {
		return nil, err
	}

	// Handle JOINs
	if len(stmt.Joins) > 0 {
		rows, err = e.executeJoins(rows, table.Schema, stmt.Joins)
		if err != nil {
			return nil, err
		}
	}

	// Filter rows with WHERE clause
	var filteredRows []types.Row
	for _, rowData := range rows {
		row := e.deserializeRow(rowData.data, table.Schema)
		if stmt.Where != nil {
			match, err := e.evaluateWhere(stmt.Where, &row, table.Schema)
			if err != nil {
				return nil, err
			}
			if !match {
				continue
			}
		}
		filteredRows = append(filteredRows, row)
	}

	// Handle DISTINCT
	if stmt.Distinct {
		filteredRows = e.removeDuplicates(filteredRows)
	}

	// Handle ORDER BY
	if len(stmt.OrderBy) > 0 {
		e.sortRows(filteredRows, stmt.OrderBy, table.Schema)
	}

	// Handle LIMIT
	if stmt.Limit != nil && *stmt.Limit < len(filteredRows) {
		filteredRows = filteredRows[:*stmt.Limit]
	}

	// Project columns
	result := &QueryResult{
		RowCount: int64(len(filteredRows)),
	}

	// Determine output columns
	for _, col := range stmt.Columns {
		if col.Star {
			for _, c := range table.Schema.Columns {
				result.Columns = append(result.Columns, c.Name)
			}
		} else if colRef, ok := col.Expr.(*ast.ColumnRef); ok {
			if col.Alias != "" {
				result.Columns = append(result.Columns, col.Alias)
			} else {
				result.Columns = append(result.Columns, colRef.Column)
			}
		} else {
			if col.Alias != "" {
				result.Columns = append(result.Columns, col.Alias)
			} else {
				result.Columns = append(result.Columns, col.Expr.String())
			}
		}
	}

	// Build result rows
	for _, row := range filteredRows {
		var resultRow types.Row
		for _, col := range stmt.Columns {
			if col.Star {
				resultRow.Values = append(resultRow.Values, row.Values...)
			} else {
				val, err := e.evaluateExpr(col.Expr, &row, table.Schema)
				if err != nil {
					return nil, err
				}
				resultRow.Values = append(resultRow.Values, val)
			}
		}
		result.Rows = append(result.Rows, resultRow)
	}

	return result, nil
}

// findUsableIndex finds an index that can be used for the WHERE clause.
func (e *Executor) findUsableIndex(where ast.Expression, tableName string) *IndexInfo {
	if where == nil {
		return nil
	}

	// Look for simple equality conditions on indexed columns
	if binExpr, ok := where.(*ast.BinaryExpr); ok && binExpr.Op == ast.OpEq {
		if colRef, ok := binExpr.Left.(*ast.ColumnRef); ok {
			for _, idx := range e.catalog.indexes {
				if idx.TableName == tableName && len(idx.Columns) == 1 && idx.Columns[0] == colRef.Column {
					return idx
				}
			}
		}
	}

	return nil
}

// indexScan uses an index to scan rows.
func (e *Executor) indexScan(idx *IndexInfo, where ast.Expression, table *TableInfo) ([]rowWithRID, error) {
	// Extract key value from WHERE
	binExpr := where.(*ast.BinaryExpr)
	keyVal, err := e.evaluateExpr(binExpr.Right, nil, nil)
	if err != nil {
		return nil, err
	}

	// Search index
	rid, err := idx.BTree.Search(keyVal)
	if err != nil {
		if err == btree.ErrKeyNotFound {
			return nil, nil
		}
		return nil, err
	}

	// Fetch the row
	pg, err := e.bufferPool.FetchPage(rid.PageID)
	if err != nil {
		return nil, err
	}
	defer e.bufferPool.UnpinPage(rid.PageID, false)

	data, err := pg.GetRecord(rid.SlotID)
	if err != nil {
		return nil, err
	}

	return []rowWithRID{{data: data, rid: rid}}, nil
}

// executeUpdate executes an UPDATE query.
func (e *Executor) executeUpdate(stmt *ast.UpdateStatement) (*QueryResult, error) {
	table, exists := e.catalog.tables[stmt.Table]
	if !exists {
		return nil, ErrTableNotFound
	}

	rows, err := e.scanTable(stmt.Table)
	if err != nil {
		return nil, err
	}

	var updated int64
	for _, rowData := range rows {
		row := e.deserializeRow(rowData.data, table.Schema)

		// Check WHERE condition
		if stmt.Where != nil {
			match, err := e.evaluateWhere(stmt.Where, &row, table.Schema)
			if err != nil {
				return nil, err
			}
			if !match {
				continue
			}
		}

		// Apply updates
		for _, assign := range stmt.Assignments {
			colIdx := table.Schema.GetColumnIndex(assign.Column)
			if colIdx < 0 {
				return nil, ErrColumnNotFound
			}
			val, err := e.evaluateExpr(assign.Value, &row, table.Schema)
			if err != nil {
				return nil, err
			}
			row.Values[colIdx] = val
		}

		// Update the record
		newData := e.serializeRow(&row)
		pg, err := e.bufferPool.FetchPage(rowData.rid.PageID)
		if err != nil {
			return nil, err
		}

		err = pg.UpdateRecord(rowData.rid.SlotID, newData)
		e.bufferPool.UnpinPage(rowData.rid.PageID, true)
		if err != nil {
			return nil, err
		}

		updated++
	}

	return &QueryResult{
		Message:  fmt.Sprintf("Updated %d row(s)", updated),
		RowCount: updated,
	}, nil
}

// executeDelete executes a DELETE query.
func (e *Executor) executeDelete(stmt *ast.DeleteStatement) (*QueryResult, error) {
	table, exists := e.catalog.tables[stmt.Table]
	if !exists {
		return nil, ErrTableNotFound
	}

	rows, err := e.scanTable(stmt.Table)
	if err != nil {
		return nil, err
	}

	var deleted int64
	for _, rowData := range rows {
		row := e.deserializeRow(rowData.data, table.Schema)

		// Check WHERE condition
		if stmt.Where != nil {
			match, err := e.evaluateWhere(stmt.Where, &row, table.Schema)
			if err != nil {
				return nil, err
			}
			if !match {
				continue
			}
		}

		// Delete the record
		pg, err := e.bufferPool.FetchPage(rowData.rid.PageID)
		if err != nil {
			return nil, err
		}

		err = pg.DeleteRecord(rowData.rid.SlotID)
		e.bufferPool.UnpinPage(rowData.rid.PageID, true)
		if err != nil {
			return nil, err
		}

		// Remove from indexes
		for _, idx := range e.catalog.indexes {
			if idx.TableName == stmt.Table {
				colIdx := table.Schema.GetColumnIndex(idx.Columns[0])
				if colIdx >= 0 && colIdx < len(row.Values) {
					idx.BTree.Delete(row.Values[colIdx])
				}
			}
		}

		table.RowCount--
		deleted++
	}

	return &QueryResult{
		Message:  fmt.Sprintf("Deleted %d row(s)", deleted),
		RowCount: deleted,
	}, nil
}

// executeJoins executes JOIN operations.
func (e *Executor) executeJoins(leftRows []rowWithRID, leftSchema *types.Schema, joins []ast.JoinClause) ([]rowWithRID, error) {
	result := leftRows

	for _, join := range joins {
		rightTable, exists := e.catalog.tables[join.Table.Name]
		if !exists {
			return nil, ErrTableNotFound
		}

		rightRows, err := e.scanTable(join.Table.Name)
		if err != nil {
			return nil, err
		}

		var joinedRows []rowWithRID

		for _, leftRowData := range result {
			leftRow := e.deserializeRow(leftRowData.data, leftSchema)
			matched := false

			for _, rightRowData := range rightRows {
				rightRow := e.deserializeRow(rightRowData.data, rightTable.Schema)

				// Evaluate join condition
				combinedRow := types.Row{Values: append(leftRow.Values, rightRow.Values...)}
				combinedSchema := &types.Schema{
					Columns: append(leftSchema.Columns, rightTable.Schema.Columns...),
				}

				match, err := e.evaluateWhere(join.Condition, &combinedRow, combinedSchema)
				if err != nil {
					return nil, err
				}

				if match {
					matched = true
					// Serialize combined row
					joinedData := e.serializeRow(&combinedRow)
					joinedRows = append(joinedRows, rowWithRID{data: joinedData, rid: leftRowData.rid})
				}
			}

			// Handle LEFT JOIN - include left row even if no match
			if !matched && join.Type == ast.JoinLeft {
				nullRow := types.Row{Values: make([]types.Value, len(rightTable.Schema.Columns))}
				for i := range nullRow.Values {
					nullRow.Values[i] = types.NewNullValue()
				}
				combinedRow := types.Row{Values: append(leftRow.Values, nullRow.Values...)}
				joinedData := e.serializeRow(&combinedRow)
				joinedRows = append(joinedRows, rowWithRID{data: joinedData, rid: leftRowData.rid})
			}
		}

		result = joinedRows
		leftSchema = &types.Schema{
			Columns: append(leftSchema.Columns, rightTable.Schema.Columns...),
		}
	}

	return result, nil
}

// evaluateWhere evaluates a WHERE clause expression.
func (e *Executor) evaluateWhere(expr ast.Expression, row *types.Row, schema *types.Schema) (bool, error) {
	val, err := e.evaluateExpr(expr, row, schema)
	if err != nil {
		return false, err
	}
	return val.BoolVal, nil
}

// evaluateExpr evaluates an expression.
func (e *Executor) evaluateExpr(expr ast.Expression, row *types.Row, schema *types.Schema) (types.Value, error) {
	switch ex := expr.(type) {
	case *ast.Literal:
		return ex.Value, nil

	case *ast.ColumnRef:
		if row == nil || schema == nil {
			return types.Value{}, ErrInvalidQuery
		}
		idx := schema.GetColumnIndex(ex.Column)
		if idx < 0 {
			return types.Value{}, ErrColumnNotFound
		}
		if idx >= len(row.Values) {
			return types.NewNullValue(), nil
		}
		return row.Values[idx], nil

	case *ast.BinaryExpr:
		left, err := e.evaluateExpr(ex.Left, row, schema)
		if err != nil {
			return types.Value{}, err
		}

		// Handle IS NULL / IS NOT NULL
		if ex.Op == ast.OpIsNull {
			return types.NewBoolValue(left.IsNull), nil
		}
		if ex.Op == ast.OpIsNotNull {
			return types.NewBoolValue(!left.IsNull), nil
		}

		right, err := e.evaluateExpr(ex.Right, row, schema)
		if err != nil {
			return types.Value{}, err
		}

		return e.evaluateBinaryOp(ex.Op, left, right)

	case *ast.UnaryExpr:
		val, err := e.evaluateExpr(ex.Expr, row, schema)
		if err != nil {
			return types.Value{}, err
		}

		switch ex.Op {
		case ast.OpNot:
			return types.NewBoolValue(!val.BoolVal), nil
		case ast.OpNegate:
			return types.NewIntValue(-val.IntVal), nil
		}

	case *ast.BetweenExpr:
		val, err := e.evaluateExpr(ex.Expr, row, schema)
		if err != nil {
			return types.Value{}, err
		}
		low, err := e.evaluateExpr(ex.Low, row, schema)
		if err != nil {
			return types.Value{}, err
		}
		high, err := e.evaluateExpr(ex.High, row, schema)
		if err != nil {
			return types.Value{}, err
		}

		result := val.Compare(low) >= 0 && val.Compare(high) <= 0
		if ex.Not {
			result = !result
		}
		return types.NewBoolValue(result), nil

	case *ast.FunctionCall:
		return e.evaluateFunction(ex, row, schema)

	case *ast.ListExpr:
		// ListExpr is handled in IN operator
		return types.Value{}, nil
	}

	return types.Value{}, ErrInvalidQuery
}

// evaluateBinaryOp evaluates a binary operation.
func (e *Executor) evaluateBinaryOp(op ast.BinaryOp, left, right types.Value) (types.Value, error) {
	switch op {
	case ast.OpEq:
		return types.NewBoolValue(left.Compare(right) == 0), nil
	case ast.OpNeq:
		return types.NewBoolValue(left.Compare(right) != 0), nil
	case ast.OpLt:
		return types.NewBoolValue(left.Compare(right) < 0), nil
	case ast.OpLte:
		return types.NewBoolValue(left.Compare(right) <= 0), nil
	case ast.OpGt:
		return types.NewBoolValue(left.Compare(right) > 0), nil
	case ast.OpGte:
		return types.NewBoolValue(left.Compare(right) >= 0), nil
	case ast.OpAnd:
		return types.NewBoolValue(left.BoolVal && right.BoolVal), nil
	case ast.OpOr:
		return types.NewBoolValue(left.BoolVal || right.BoolVal), nil
	case ast.OpAdd:
		return types.NewIntValue(left.IntVal + right.IntVal), nil
	case ast.OpSub:
		return types.NewIntValue(left.IntVal - right.IntVal), nil
	case ast.OpMul:
		return types.NewIntValue(left.IntVal * right.IntVal), nil
	case ast.OpDiv:
		if right.IntVal == 0 {
			return types.Value{}, errors.New("division by zero")
		}
		return types.NewIntValue(left.IntVal / right.IntVal), nil
	case ast.OpLike:
		pattern := right.StrVal
		text := left.StrVal
		return types.NewBoolValue(matchLike(text, pattern)), nil
	case ast.OpIn:
		// Right should be a list - handled specially
		return types.Value{}, nil
	}

	return types.Value{}, ErrInvalidQuery
}

// matchLike implements simple LIKE pattern matching.
func matchLike(text, pattern string) bool {
	// Convert SQL LIKE pattern to simple matching
	// % matches any sequence, _ matches any single character
	pattern = strings.ReplaceAll(pattern, "%", ".*")
	pattern = strings.ReplaceAll(pattern, "_", ".")
	pattern = "^" + pattern + "$"

	// Simple matching without regex for now
	if strings.Contains(pattern, ".*") {
		parts := strings.Split(strings.Trim(pattern, "^$"), ".*")
		pos := 0
		for i, part := range parts {
			part = strings.ReplaceAll(part, ".", "")
			if part == "" {
				continue
			}
			idx := strings.Index(text[pos:], part)
			if idx < 0 {
				return false
			}
			if i == 0 && !strings.HasPrefix(pattern, "^.*") && idx != 0 {
				return false
			}
			pos += idx + len(part)
		}
		return true
	}

	return strings.EqualFold(text, strings.Trim(pattern, "^$"))
}

// evaluateFunction evaluates a function call.
func (e *Executor) evaluateFunction(fn *ast.FunctionCall, row *types.Row, schema *types.Schema) (types.Value, error) {
	switch strings.ToUpper(fn.Name) {
	case "COUNT":
		// Aggregate functions handled separately
		return types.NewIntValue(1), nil
	case "UPPER":
		if len(fn.Args) > 0 {
			val, err := e.evaluateExpr(fn.Args[0], row, schema)
			if err != nil {
				return types.Value{}, err
			}
			return types.NewStringValue(strings.ToUpper(val.StrVal)), nil
		}
	case "LOWER":
		if len(fn.Args) > 0 {
			val, err := e.evaluateExpr(fn.Args[0], row, schema)
			if err != nil {
				return types.Value{}, err
			}
			return types.NewStringValue(strings.ToLower(val.StrVal)), nil
		}
	case "LENGTH":
		if len(fn.Args) > 0 {
			val, err := e.evaluateExpr(fn.Args[0], row, schema)
			if err != nil {
				return types.Value{}, err
			}
			return types.NewIntValue(int64(len(val.StrVal))), nil
		}
	case "ABS":
		if len(fn.Args) > 0 {
			val, err := e.evaluateExpr(fn.Args[0], row, schema)
			if err != nil {
				return types.Value{}, err
			}
			if val.IntVal < 0 {
				return types.NewIntValue(-val.IntVal), nil
			}
			return val, nil
		}
	}

	return types.Value{}, fmt.Errorf("unknown function: %s", fn.Name)
}

// removeDuplicates removes duplicate rows.
func (e *Executor) removeDuplicates(rows []types.Row) []types.Row {
	seen := make(map[string]bool)
	var result []types.Row

	for _, row := range rows {
		key := e.rowKey(&row)
		if !seen[key] {
			seen[key] = true
			result = append(result, row)
		}
	}

	return result
}

func (e *Executor) rowKey(row *types.Row) string {
	var parts []string
	for _, v := range row.Values {
		parts = append(parts, v.String())
	}
	return strings.Join(parts, "|")
}

// sortRows sorts rows by ORDER BY columns.
func (e *Executor) sortRows(rows []types.Row, orderBy []ast.OrderByColumn, schema *types.Schema) {
	sort.Slice(rows, func(i, j int) bool {
		for _, col := range orderBy {
			var vi, vj types.Value
			if colRef, ok := col.Expr.(*ast.ColumnRef); ok {
				idx := schema.GetColumnIndex(colRef.Column)
				if idx >= 0 {
					vi = rows[i].Values[idx]
					vj = rows[j].Values[idx]
				}
			}

			cmp := vi.Compare(vj)
			if cmp != 0 {
				if col.Desc {
					return cmp > 0
				}
				return cmp < 0
			}
		}
		return false
	})
}

// serializeRow serializes a row to bytes.
func (e *Executor) serializeRow(row *types.Row) []byte {
	buf := new(bytes.Buffer)
	binary.Write(buf, binary.LittleEndian, uint16(len(row.Values)))
	for _, v := range row.Values {
		buf.Write(v.Serialize())
	}
	return buf.Bytes()
}

// deserializeRow deserializes a row from bytes.
func (e *Executor) deserializeRow(data []byte, schema *types.Schema) types.Row {
	row := types.Row{}
	if len(data) < 2 {
		return row
	}

	numValues := binary.LittleEndian.Uint16(data[0:2])
	offset := 2

	for i := uint16(0); i < numValues && offset < len(data); i++ {
		val, n := types.DeserializeValue(data[offset:])
		row.Values = append(row.Values, val)
		offset += n
	}

	return row
}

// GetCatalog returns the catalog for inspection.
func (e *Executor) GetCatalog() *Catalog {
	return e.catalog
}

// GetTable returns table info.
func (c *Catalog) GetTable(name string) (*TableInfo, bool) {
	t, ok := c.tables[name]
	return t, ok
}

// GetIndex returns index info.
func (c *Catalog) GetIndex(name string) (*IndexInfo, bool) {
	i, ok := c.indexes[name]
	return i, ok
}

// ListTables returns all table names.
func (c *Catalog) ListTables() []string {
	var names []string
	for name := range c.tables {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
