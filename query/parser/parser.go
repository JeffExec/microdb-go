package parser

import (
	"fmt"
	"strconv"

	"github.com/microdb/microdb-go/internal/types"
	"github.com/microdb/microdb-go/query/ast"
)

// Parser parses SQL statements.
type Parser struct {
	lexer     *Lexer
	curToken  Token
	peekToken Token
	errors    []string
}

// NewParser creates a new parser.
func NewParser(input string) *Parser {
	p := &Parser{lexer: NewLexer(input)}
	// Read two tokens to initialize curToken and peekToken
	p.nextToken()
	p.nextToken()
	return p
}

// Parse parses the SQL input and returns a statement.
func (p *Parser) Parse() (ast.Statement, error) {
	var stmt ast.Statement

	switch p.curToken.Type {
	case TokenSelect:
		stmt = p.parseSelectStatement()
	case TokenInsert:
		stmt = p.parseInsertStatement()
	case TokenUpdate:
		stmt = p.parseUpdateStatement()
	case TokenDelete:
		stmt = p.parseDeleteStatement()
	case TokenCreate:
		stmt = p.parseCreateStatement()
	case TokenDrop:
		stmt = p.parseDropStatement()
	default:
		p.addError(fmt.Sprintf("unexpected token: %s", p.curToken.Literal))
	}

	if len(p.errors) > 0 {
		return nil, fmt.Errorf("parse errors: %v", p.errors)
	}

	return stmt, nil
}

// Errors returns parse errors.
func (p *Parser) Errors() []string {
	return p.errors
}

func (p *Parser) nextToken() {
	p.curToken = p.peekToken
	p.peekToken = p.lexer.NextToken()
}

func (p *Parser) addError(msg string) {
	p.errors = append(p.errors, msg)
}

func (p *Parser) expectPeek(t TokenType) bool {
	if p.peekToken.Type == t {
		p.nextToken()
		return true
	}
	p.addError(fmt.Sprintf("expected %v, got %v", t, p.peekToken.Type))
	return false
}

func (p *Parser) curTokenIs(t TokenType) bool {
	return p.curToken.Type == t
}

func (p *Parser) peekTokenIs(t TokenType) bool {
	return p.peekToken.Type == t
}

// parseSelectStatement parses a SELECT statement.
func (p *Parser) parseSelectStatement() *ast.SelectStatement {
	stmt := &ast.SelectStatement{}

	p.nextToken() // consume SELECT

	// Check for DISTINCT
	if p.curTokenIs(TokenDistinct) {
		stmt.Distinct = true
		p.nextToken()
	}

	// Parse columns
	stmt.Columns = p.parseSelectColumns()

	// Parse FROM
	if p.curTokenIs(TokenFrom) {
		p.nextToken()
		stmt.From = p.parseTableRef()
	}

	// Parse JOINs
	for p.curTokenIs(TokenJoin) || p.curTokenIs(TokenInner) || p.curTokenIs(TokenLeft) || p.curTokenIs(TokenRight) || p.curTokenIs(TokenFull) {
		join := p.parseJoinClause()
		if join != nil {
			stmt.Joins = append(stmt.Joins, *join)
		}
	}

	// Parse WHERE
	if p.curTokenIs(TokenWhere) {
		p.nextToken()
		stmt.Where = p.parseExpression(0)
	}

	// Parse ORDER BY
	if p.curTokenIs(TokenOrder) && p.peekTokenIs(TokenBy) {
		p.nextToken() // consume ORDER
		p.nextToken() // consume BY
		stmt.OrderBy = p.parseOrderBy()
	}

	// Parse LIMIT
	if p.curTokenIs(TokenLimit) {
		p.nextToken()
		if p.curTokenIs(TokenNumber) {
			limit, _ := strconv.Atoi(p.curToken.Literal)
			stmt.Limit = &limit
			p.nextToken()
		}
	}

	return stmt
}

func (p *Parser) parseSelectColumns() []ast.SelectColumn {
	var columns []ast.SelectColumn

	for {
		if p.curTokenIs(TokenStar) {
			columns = append(columns, ast.SelectColumn{Star: true})
			p.nextToken()
		} else {
			col := ast.SelectColumn{Expr: p.parseExpression(0)}

			// Check for alias
			if p.curTokenIs(TokenAs) {
				p.nextToken()
				if p.curTokenIs(TokenIdent) {
					col.Alias = p.curToken.Literal
					p.nextToken()
				}
			} else if p.curTokenIs(TokenIdent) {
				col.Alias = p.curToken.Literal
				p.nextToken()
			}

			columns = append(columns, col)
		}

		if !p.curTokenIs(TokenComma) {
			break
		}
		p.nextToken() // consume comma
	}

	return columns
}

func (p *Parser) parseTableRef() *ast.TableRef {
	ref := &ast.TableRef{Name: p.curToken.Literal}
	p.nextToken()

	// Check for alias
	if p.curTokenIs(TokenAs) {
		p.nextToken()
	}
	if p.curTokenIs(TokenIdent) {
		ref.Alias = p.curToken.Literal
		p.nextToken()
	}

	return ref
}

func (p *Parser) parseJoinClause() *ast.JoinClause {
	join := &ast.JoinClause{Type: ast.JoinInner}

	// Determine join type
	switch p.curToken.Type {
	case TokenLeft:
		join.Type = ast.JoinLeft
		p.nextToken()
	case TokenRight:
		join.Type = ast.JoinRight
		p.nextToken()
	case TokenFull:
		join.Type = ast.JoinFull
		p.nextToken()
	case TokenInner:
		p.nextToken()
	}

	if p.curTokenIs(TokenJoin) {
		p.nextToken()
	}

	// Parse table
	join.Table = p.parseTableRef()

	// Parse ON condition
	if p.curTokenIs(TokenOn) {
		p.nextToken()
		join.Condition = p.parseExpression(0)
	}

	return join
}

func (p *Parser) parseOrderBy() []ast.OrderByColumn {
	var columns []ast.OrderByColumn

	for {
		col := ast.OrderByColumn{Expr: p.parseExpression(0)}

		if p.curTokenIs(TokenDesc) {
			col.Desc = true
			p.nextToken()
		} else if p.curTokenIs(TokenAsc) {
			p.nextToken()
		}

		columns = append(columns, col)

		if !p.curTokenIs(TokenComma) {
			break
		}
		p.nextToken()
	}

	return columns
}

// parseInsertStatement parses an INSERT statement.
func (p *Parser) parseInsertStatement() *ast.InsertStatement {
	stmt := &ast.InsertStatement{}

	p.nextToken() // consume INSERT
	if !p.curTokenIs(TokenInto) {
		p.addError("expected INTO")
		return nil
	}
	p.nextToken() // consume INTO

	if !p.curTokenIs(TokenIdent) {
		p.addError("expected table name")
		return nil
	}
	stmt.Table = p.curToken.Literal
	p.nextToken()

	// Parse optional column list
	if p.curTokenIs(TokenLParen) {
		p.nextToken()
		for {
			if p.curTokenIs(TokenIdent) {
				stmt.Columns = append(stmt.Columns, p.curToken.Literal)
				p.nextToken()
			}
			if !p.curTokenIs(TokenComma) {
				break
			}
			p.nextToken()
		}
		if !p.curTokenIs(TokenRParen) {
			p.addError("expected )")
			return nil
		}
		p.nextToken()
	}

	// Parse VALUES
	if !p.curTokenIs(TokenValues) {
		p.addError("expected VALUES")
		return nil
	}
	p.nextToken()

	// Parse value rows
	for {
		if !p.curTokenIs(TokenLParen) {
			p.addError("expected (")
			return nil
		}
		p.nextToken()

		var row []ast.Expression
		for {
			row = append(row, p.parseExpression(0))
			if !p.curTokenIs(TokenComma) {
				break
			}
			p.nextToken()
		}
		stmt.Values = append(stmt.Values, row)

		if !p.curTokenIs(TokenRParen) {
			p.addError("expected )")
			return nil
		}
		p.nextToken()

		if !p.curTokenIs(TokenComma) {
			break
		}
		p.nextToken()
	}

	return stmt
}

// parseUpdateStatement parses an UPDATE statement.
func (p *Parser) parseUpdateStatement() *ast.UpdateStatement {
	stmt := &ast.UpdateStatement{}

	p.nextToken() // consume UPDATE

	if !p.curTokenIs(TokenIdent) {
		p.addError("expected table name")
		return nil
	}
	stmt.Table = p.curToken.Literal
	p.nextToken()

	if !p.curTokenIs(TokenSet) {
		p.addError("expected SET")
		return nil
	}
	p.nextToken()

	// Parse assignments
	for {
		if !p.curTokenIs(TokenIdent) {
			p.addError("expected column name")
			return nil
		}
		column := p.curToken.Literal
		p.nextToken()

		if !p.curTokenIs(TokenEq) {
			p.addError("expected =")
			return nil
		}
		p.nextToken()

		value := p.parseExpression(0)
		stmt.Assignments = append(stmt.Assignments, ast.Assignment{Column: column, Value: value})

		if !p.curTokenIs(TokenComma) {
			break
		}
		p.nextToken()
	}

	// Parse WHERE
	if p.curTokenIs(TokenWhere) {
		p.nextToken()
		stmt.Where = p.parseExpression(0)
	}

	return stmt
}

// parseDeleteStatement parses a DELETE statement.
func (p *Parser) parseDeleteStatement() *ast.DeleteStatement {
	stmt := &ast.DeleteStatement{}

	p.nextToken() // consume DELETE

	if !p.curTokenIs(TokenFrom) {
		p.addError("expected FROM")
		return nil
	}
	p.nextToken()

	if !p.curTokenIs(TokenIdent) {
		p.addError("expected table name")
		return nil
	}
	stmt.Table = p.curToken.Literal
	p.nextToken()

	// Parse WHERE
	if p.curTokenIs(TokenWhere) {
		p.nextToken()
		stmt.Where = p.parseExpression(0)
	}

	return stmt
}

// parseCreateStatement parses CREATE TABLE or CREATE INDEX.
func (p *Parser) parseCreateStatement() ast.Statement {
	p.nextToken() // consume CREATE

	if p.curTokenIs(TokenUnique) {
		p.nextToken()
		return p.parseCreateIndex(true)
	}

	if p.curTokenIs(TokenIndex) {
		return p.parseCreateIndex(false)
	}

	if p.curTokenIs(TokenTable) {
		return p.parseCreateTable()
	}

	p.addError("expected TABLE or INDEX after CREATE")
	return nil
}

func (p *Parser) parseCreateTable() *ast.CreateTableStatement {
	stmt := &ast.CreateTableStatement{}
	p.nextToken() // consume TABLE

	// Check for IF NOT EXISTS
	if p.curTokenIs(TokenIf) {
		p.nextToken()
		if p.curTokenIs(TokenNot) {
			p.nextToken()
			if p.curTokenIs(TokenExists) {
				stmt.IfNotExists = true
				p.nextToken()
			}
		}
	}

	if !p.curTokenIs(TokenIdent) {
		p.addError("expected table name")
		return nil
	}
	stmt.Table = p.curToken.Literal
	p.nextToken()

	if !p.curTokenIs(TokenLParen) {
		p.addError("expected (")
		return nil
	}
	p.nextToken()

	// Parse column definitions
	for {
		if p.curTokenIs(TokenPrimary) {
			// PRIMARY KEY (col1, col2)
			p.nextToken()
			if p.curTokenIs(TokenKey) {
				p.nextToken()
				if p.curTokenIs(TokenLParen) {
					p.nextToken()
					for {
						if p.curTokenIs(TokenIdent) {
							stmt.PrimaryKey = append(stmt.PrimaryKey, p.curToken.Literal)
							p.nextToken()
						}
						if !p.curTokenIs(TokenComma) {
							break
						}
						p.nextToken()
					}
					if p.curTokenIs(TokenRParen) {
						p.nextToken()
					}
				}
			}
		} else if p.curTokenIs(TokenIdent) {
			col := p.parseColumnDef()
			if col != nil {
				stmt.Columns = append(stmt.Columns, *col)
			}
		}

		if !p.curTokenIs(TokenComma) {
			break
		}
		p.nextToken()
	}

	if !p.curTokenIs(TokenRParen) {
		p.addError("expected )")
		return nil
	}
	p.nextToken()

	return stmt
}

func (p *Parser) parseColumnDef() *ast.ColumnDef {
	col := &ast.ColumnDef{Name: p.curToken.Literal}
	p.nextToken()

	// Parse type
	switch p.curToken.Type {
	case TokenInteger:
		col.Type = types.TypeInt
	case TokenText:
		col.Type = types.TypeString
	case TokenBoolean:
		col.Type = types.TypeBool
	default:
		p.addError(fmt.Sprintf("unknown type: %s", p.curToken.Literal))
		return nil
	}
	p.nextToken()

	// Parse constraints
	for {
		if p.curTokenIs(TokenNot) {
			p.nextToken()
			if p.curTokenIs(TokenNull) {
				col.NotNull = true
				p.nextToken()
			}
		} else if p.curTokenIs(TokenPrimary) {
			p.nextToken()
			if p.curTokenIs(TokenKey) {
				col.PrimaryKey = true
				p.nextToken()
			}
		} else if p.curTokenIs(TokenDefault) {
			p.nextToken()
			col.Default = p.parseExpression(0)
		} else {
			break
		}
	}

	return col
}

func (p *Parser) parseCreateIndex(unique bool) *ast.CreateIndexStatement {
	stmt := &ast.CreateIndexStatement{Unique: unique}
	p.nextToken() // consume INDEX

	// Check for IF NOT EXISTS
	if p.curTokenIs(TokenIf) {
		p.nextToken()
		if p.curTokenIs(TokenNot) {
			p.nextToken()
			if p.curTokenIs(TokenExists) {
				stmt.IfNotExists = true
				p.nextToken()
			}
		}
	}

	if !p.curTokenIs(TokenIdent) {
		p.addError("expected index name")
		return nil
	}
	stmt.IndexName = p.curToken.Literal
	p.nextToken()

	if !p.curTokenIs(TokenOn) {
		p.addError("expected ON")
		return nil
	}
	p.nextToken()

	if !p.curTokenIs(TokenIdent) {
		p.addError("expected table name")
		return nil
	}
	stmt.Table = p.curToken.Literal
	p.nextToken()

	if !p.curTokenIs(TokenLParen) {
		p.addError("expected (")
		return nil
	}
	p.nextToken()

	// Parse columns
	for {
		if p.curTokenIs(TokenIdent) {
			stmt.Columns = append(stmt.Columns, p.curToken.Literal)
			p.nextToken()
		}
		if !p.curTokenIs(TokenComma) {
			break
		}
		p.nextToken()
	}

	if !p.curTokenIs(TokenRParen) {
		p.addError("expected )")
		return nil
	}
	p.nextToken()

	return stmt
}

// parseDropStatement parses DROP TABLE.
func (p *Parser) parseDropStatement() ast.Statement {
	p.nextToken() // consume DROP

	if p.curTokenIs(TokenTable) {
		stmt := &ast.DropTableStatement{}
		p.nextToken()

		if p.curTokenIs(TokenIf) {
			p.nextToken()
			if p.curTokenIs(TokenExists) {
				stmt.IfExists = true
				p.nextToken()
			}
		}

		if !p.curTokenIs(TokenIdent) {
			p.addError("expected table name")
			return nil
		}
		stmt.Table = p.curToken.Literal
		p.nextToken()

		return stmt
	}

	p.addError("expected TABLE after DROP")
	return nil
}

// Operator precedence
const (
	_           int = iota
	precLowest
	precOr
	precAnd
	precNot
	precCompare
	precAdd
	precMul
)

func (p *Parser) getPrecedence(t TokenType) int {
	switch t {
	case TokenOr:
		return precOr
	case TokenAnd:
		return precAnd
	case TokenNot:
		return precNot
	case TokenEq, TokenNeq, TokenLt, TokenLte, TokenGt, TokenGte, TokenLike, TokenIn, TokenIs, TokenBetween:
		return precCompare
	case TokenPlus, TokenMinus:
		return precAdd
	case TokenStar, TokenSlash:
		return precMul
	case TokenEOF, TokenRParen, TokenComma, TokenSemicolon, TokenFrom, TokenWhere, TokenOrder, TokenLimit, TokenAs, TokenOn, TokenJoin, TokenInner, TokenLeft, TokenRight, TokenFull, TokenSet, TokenAsc, TokenDesc, TokenBy, TokenValues, TokenInto:
		// Terminating tokens - return 0 to stop expression parsing
		return 0
	default:
		return precLowest
	}
}

// parseExpression parses an expression with precedence climbing.
func (p *Parser) parseExpression(precedence int) ast.Expression {
	left := p.parsePrimaryExpression()
	if left == nil {
		return nil
	}

	for precedence < p.getPrecedence(p.curToken.Type) {
		left = p.parseInfixExpression(left)
		if left == nil {
			return nil
		}
	}

	return left
}

func (p *Parser) parsePrimaryExpression() ast.Expression {
	switch p.curToken.Type {
	case TokenIdent:
		return p.parseColumnOrFunction()
	case TokenNumber:
		val, _ := strconv.ParseInt(p.curToken.Literal, 10, 64)
		lit := &ast.Literal{Value: types.NewIntValue(val)}
		p.nextToken()
		return lit
	case TokenString:
		lit := &ast.Literal{Value: types.NewStringValue(p.curToken.Literal)}
		p.nextToken()
		return lit
	case TokenTrue:
		lit := &ast.Literal{Value: types.NewBoolValue(true)}
		p.nextToken()
		return lit
	case TokenFalse:
		lit := &ast.Literal{Value: types.NewBoolValue(false)}
		p.nextToken()
		return lit
	case TokenNull:
		lit := &ast.Literal{Value: types.NewNullValue()}
		p.nextToken()
		return lit
	case TokenNot:
		p.nextToken()
		expr := p.parseExpression(precNot)
		return &ast.UnaryExpr{Op: ast.OpNot, Expr: expr}
	case TokenMinus:
		p.nextToken()
		expr := p.parseExpression(precMul)
		return &ast.UnaryExpr{Op: ast.OpNegate, Expr: expr}
	case TokenLParen:
		p.nextToken()
		expr := p.parseExpression(precLowest)
		if !p.curTokenIs(TokenRParen) {
			p.addError("expected )")
			return nil
		}
		p.nextToken()
		return expr
	default:
		p.addError(fmt.Sprintf("unexpected token in expression: %s", p.curToken.Literal))
		p.nextToken()
		return nil
	}
}

func (p *Parser) parseColumnOrFunction() ast.Expression {
	name := p.curToken.Literal
	p.nextToken()

	// Check for function call
	if p.curTokenIs(TokenLParen) {
		return p.parseFunctionCall(name)
	}

	// Check for table.column
	if p.curTokenIs(TokenDot) {
		p.nextToken()
		if p.curTokenIs(TokenIdent) {
			colRef := &ast.ColumnRef{Table: name, Column: p.curToken.Literal}
			p.nextToken()
			return colRef
		}
	}

	return &ast.ColumnRef{Column: name}
}

func (p *Parser) parseFunctionCall(name string) ast.Expression {
	fn := &ast.FunctionCall{Name: name}
	p.nextToken() // consume (

	if !p.curTokenIs(TokenRParen) {
		for {
			// Handle COUNT(*) case
			if p.curTokenIs(TokenStar) {
				fn.Args = append(fn.Args, &ast.ColumnRef{Column: "*"})
				p.nextToken()
			} else {
				arg := p.parseExpression(precLowest)
				fn.Args = append(fn.Args, arg)
			}
			if !p.curTokenIs(TokenComma) {
				break
			}
			p.nextToken()
		}
	}

	if !p.curTokenIs(TokenRParen) {
		p.addError("expected )")
		return nil
	}
	p.nextToken()

	return fn
}

func (p *Parser) parseInfixExpression(left ast.Expression) ast.Expression {
	switch p.curToken.Type {
	case TokenEq:
		return p.parseBinaryExpr(left, ast.OpEq)
	case TokenNeq:
		return p.parseBinaryExpr(left, ast.OpNeq)
	case TokenLt:
		return p.parseBinaryExpr(left, ast.OpLt)
	case TokenLte:
		return p.parseBinaryExpr(left, ast.OpLte)
	case TokenGt:
		return p.parseBinaryExpr(left, ast.OpGt)
	case TokenGte:
		return p.parseBinaryExpr(left, ast.OpGte)
	case TokenAnd:
		return p.parseBinaryExpr(left, ast.OpAnd)
	case TokenOr:
		return p.parseBinaryExpr(left, ast.OpOr)
	case TokenPlus:
		return p.parseBinaryExpr(left, ast.OpAdd)
	case TokenMinus:
		return p.parseBinaryExpr(left, ast.OpSub)
	case TokenStar:
		return p.parseBinaryExpr(left, ast.OpMul)
	case TokenSlash:
		return p.parseBinaryExpr(left, ast.OpDiv)
	case TokenLike:
		return p.parseBinaryExpr(left, ast.OpLike)
	case TokenIn:
		return p.parseInExpr(left)
	case TokenIs:
		return p.parseIsExpr(left)
	case TokenBetween:
		return p.parseBetweenExpr(left)
	default:
		return left
	}
}

func (p *Parser) parseBinaryExpr(left ast.Expression, op ast.BinaryOp) ast.Expression {
	prec := p.getPrecedence(p.curToken.Type)
	p.nextToken()
	right := p.parseExpression(prec)
	return &ast.BinaryExpr{Left: left, Op: op, Right: right}
}

func (p *Parser) parseInExpr(left ast.Expression) ast.Expression {
	p.nextToken() // consume IN

	if !p.curTokenIs(TokenLParen) {
		p.addError("expected (")
		return nil
	}
	p.nextToken()

	list := &ast.ListExpr{}
	for {
		list.Values = append(list.Values, p.parseExpression(precLowest))
		if !p.curTokenIs(TokenComma) {
			break
		}
		p.nextToken()
	}

	if !p.curTokenIs(TokenRParen) {
		p.addError("expected )")
		return nil
	}
	p.nextToken()

	return &ast.BinaryExpr{Left: left, Op: ast.OpIn, Right: list}
}

func (p *Parser) parseIsExpr(left ast.Expression) ast.Expression {
	p.nextToken() // consume IS

	not := false
	if p.curTokenIs(TokenNot) {
		not = true
		p.nextToken()
	}

	if !p.curTokenIs(TokenNull) {
		p.addError("expected NULL after IS")
		return nil
	}
	p.nextToken()

	if not {
		return &ast.BinaryExpr{Left: left, Op: ast.OpIsNotNull}
	}
	return &ast.BinaryExpr{Left: left, Op: ast.OpIsNull}
}

func (p *Parser) parseBetweenExpr(left ast.Expression) ast.Expression {
	p.nextToken() // consume BETWEEN
	low := p.parseExpression(precCompare)

	if !p.curTokenIs(TokenAnd) {
		p.addError("expected AND in BETWEEN")
		return nil
	}
	p.nextToken()

	high := p.parseExpression(precCompare)

	return &ast.BetweenExpr{Expr: left, Low: low, High: high}
}
