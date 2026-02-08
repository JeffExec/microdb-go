// Package parser implements a SQL lexer and parser.
package parser

import (
	"strings"
	"unicode"
)

// TokenType represents the type of a token.
type TokenType int

const (
	TokenEOF TokenType = iota
	TokenError

	// Literals
	TokenIdent
	TokenNumber
	TokenString

	// Operators
	TokenEq
	TokenNeq
	TokenLt
	TokenLte
	TokenGt
	TokenGte
	TokenPlus
	TokenMinus
	TokenStar
	TokenSlash
	TokenComma
	TokenDot
	TokenLParen
	TokenRParen
	TokenSemicolon

	// Keywords
	TokenSelect
	TokenFrom
	TokenWhere
	TokenAnd
	TokenOr
	TokenNot
	TokenInsert
	TokenInto
	TokenValues
	TokenUpdate
	TokenSet
	TokenDelete
	TokenCreate
	TokenTable
	TokenIndex
	TokenDrop
	TokenIf
	TokenExists
	TokenPrimary
	TokenKey
	TokenNull
	TokenInteger
	TokenText
	TokenBoolean
	TokenDefault
	TokenAs
	TokenOn
	TokenJoin
	TokenInner
	TokenLeft
	TokenRight
	TokenFull
	TokenOrderBy
	TokenAsc
	TokenDesc
	TokenLimit
	TokenDistinct
	TokenIn
	TokenBetween
	TokenLike
	TokenIs
	TokenTrue
	TokenFalse
	TokenUnique
	TokenOrder
	TokenBy
)

// Token represents a lexical token.
type Token struct {
	Type    TokenType
	Literal string
	Pos     int
}

// Keywords maps keyword strings to token types.
var keywords = map[string]TokenType{
	"SELECT":   TokenSelect,
	"FROM":     TokenFrom,
	"WHERE":    TokenWhere,
	"AND":      TokenAnd,
	"OR":       TokenOr,
	"NOT":      TokenNot,
	"INSERT":   TokenInsert,
	"INTO":     TokenInto,
	"VALUES":   TokenValues,
	"UPDATE":   TokenUpdate,
	"SET":      TokenSet,
	"DELETE":   TokenDelete,
	"CREATE":   TokenCreate,
	"TABLE":    TokenTable,
	"INDEX":    TokenIndex,
	"DROP":     TokenDrop,
	"IF":       TokenIf,
	"EXISTS":   TokenExists,
	"PRIMARY":  TokenPrimary,
	"KEY":      TokenKey,
	"NULL":     TokenNull,
	"INTEGER":  TokenInteger,
	"INT":      TokenInteger,
	"TEXT":     TokenText,
	"VARCHAR":  TokenText,
	"BOOLEAN":  TokenBoolean,
	"BOOL":     TokenBoolean,
	"DEFAULT":  TokenDefault,
	"AS":       TokenAs,
	"ON":       TokenOn,
	"JOIN":     TokenJoin,
	"INNER":    TokenInner,
	"LEFT":     TokenLeft,
	"RIGHT":    TokenRight,
	"FULL":     TokenFull,
	"ORDER":    TokenOrder,
	"BY":       TokenBy,
	"ASC":      TokenAsc,
	"DESC":     TokenDesc,
	"LIMIT":    TokenLimit,
	"DISTINCT": TokenDistinct,
	"IN":       TokenIn,
	"BETWEEN":  TokenBetween,
	"LIKE":     TokenLike,
	"IS":       TokenIs,
	"TRUE":     TokenTrue,
	"FALSE":    TokenFalse,
	"UNIQUE":   TokenUnique,
}

// Lexer tokenizes SQL input.
type Lexer struct {
	input   string
	pos     int
	readPos int
	ch      byte
}

// NewLexer creates a new lexer.
func NewLexer(input string) *Lexer {
	l := &Lexer{input: input}
	l.readChar()
	return l
}

// readChar reads the next character.
func (l *Lexer) readChar() {
	if l.readPos >= len(l.input) {
		l.ch = 0
	} else {
		l.ch = l.input[l.readPos]
	}
	l.pos = l.readPos
	l.readPos++
}

// peekChar returns the next character without consuming it.
func (l *Lexer) peekChar() byte {
	if l.readPos >= len(l.input) {
		return 0
	}
	return l.input[l.readPos]
}

// NextToken returns the next token.
func (l *Lexer) NextToken() Token {
	l.skipWhitespace()

	var tok Token
	tok.Pos = l.pos

	switch l.ch {
	case '=':
		tok = l.newToken(TokenEq, "=")
	case '!':
		if l.peekChar() == '=' {
			l.readChar()
			tok = Token{Type: TokenNeq, Literal: "!=", Pos: tok.Pos}
		} else {
			tok = l.newToken(TokenError, "!")
		}
	case '<':
		if l.peekChar() == '=' {
			l.readChar()
			tok = Token{Type: TokenLte, Literal: "<=", Pos: tok.Pos}
		} else if l.peekChar() == '>' {
			l.readChar()
			tok = Token{Type: TokenNeq, Literal: "<>", Pos: tok.Pos}
		} else {
			tok = l.newToken(TokenLt, "<")
		}
	case '>':
		if l.peekChar() == '=' {
			l.readChar()
			tok = Token{Type: TokenGte, Literal: ">=", Pos: tok.Pos}
		} else {
			tok = l.newToken(TokenGt, ">")
		}
	case '+':
		tok = l.newToken(TokenPlus, "+")
	case '-':
		tok = l.newToken(TokenMinus, "-")
	case '*':
		tok = l.newToken(TokenStar, "*")
	case '/':
		tok = l.newToken(TokenSlash, "/")
	case ',':
		tok = l.newToken(TokenComma, ",")
	case '.':
		tok = l.newToken(TokenDot, ".")
	case '(':
		tok = l.newToken(TokenLParen, "(")
	case ')':
		tok = l.newToken(TokenRParen, ")")
	case ';':
		tok = l.newToken(TokenSemicolon, ";")
	case '\'':
		tok.Type = TokenString
		tok.Literal = l.readString()
		return tok
	case 0:
		tok.Type = TokenEOF
		tok.Literal = ""
		return tok
	default:
		if isLetter(l.ch) {
			tok.Literal = l.readIdentifier()
			tok.Type = lookupIdent(tok.Literal)
			return tok
		} else if isDigit(l.ch) {
			tok.Type = TokenNumber
			tok.Literal = l.readNumber()
			return tok
		} else {
			tok = l.newToken(TokenError, string(l.ch))
		}
	}

	l.readChar()
	return tok
}

func (l *Lexer) newToken(tokenType TokenType, literal string) Token {
	return Token{Type: tokenType, Literal: literal, Pos: l.pos}
}

func (l *Lexer) skipWhitespace() {
	for l.ch == ' ' || l.ch == '\t' || l.ch == '\n' || l.ch == '\r' {
		l.readChar()
	}
}

func (l *Lexer) readIdentifier() string {
	start := l.pos
	for isLetter(l.ch) || isDigit(l.ch) || l.ch == '_' {
		l.readChar()
	}
	return l.input[start:l.pos]
}

func (l *Lexer) readNumber() string {
	start := l.pos
	for isDigit(l.ch) {
		l.readChar()
	}
	return l.input[start:l.pos]
}

func (l *Lexer) readString() string {
	l.readChar() // consume opening quote
	start := l.pos
	for l.ch != '\'' && l.ch != 0 {
		if l.ch == '\\' && l.peekChar() == '\'' {
			l.readChar()
		}
		l.readChar()
	}
	str := l.input[start:l.pos]
	l.readChar() // consume closing quote
	return str
}

func isLetter(ch byte) bool {
	return unicode.IsLetter(rune(ch)) || ch == '_'
}

func isDigit(ch byte) bool {
	return unicode.IsDigit(rune(ch))
}

func lookupIdent(ident string) TokenType {
	if tok, ok := keywords[strings.ToUpper(ident)]; ok {
		return tok
	}
	return TokenIdent
}
