// Package highlight splits source text into classed spans for syntax
// colouring. It knows nothing of colours: the interface maps classes to its
// own palette roles.
package highlight

import (
	"path/filepath"
	"strings"
	"sync"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// Class is what a span of code is.
type Class uint8

const (
	Plain Class = iota
	Keyword
	String
	Comment
	Number
	Function
	Type
	Operator
	Meta // preprocessor, attributes, decorators
)

// Span is a run of one class within a line, in byte offsets.
type Span struct {
	Start, End int
	Class      Class
}

// MaxBytes is the largest text highlighted; longer text stays plain, so a
// minified or generated file never stalls the interface.
const MaxBytes = 512 << 10

var (
	mu    sync.Mutex
	cache = map[string]chroma.Lexer{}
)

// lexerFor finds the lexer for a file name, or nil.
func lexerFor(path string) chroma.Lexer {
	name := filepath.Base(path)
	mu.Lock()
	defer mu.Unlock()
	key := strings.ToLower(filepath.Ext(name))
	if key == "" {
		key = name
	}
	if l, ok := cache[key]; ok {
		return l
	}
	l := lexers.Match(name)
	if l != nil {
		l = chroma.Coalesce(l)
	}
	cache[key] = l
	return l
}

// Supported reports whether path has a known language.
func Supported(path string) bool { return lexerFor(path) != nil }

// Lines highlights lines as one text, so constructs spanning lines (block
// comments, multi-line strings) colour correctly, and returns each line's
// spans. Unknown languages and oversized text give nil.
func Lines(path string, lines []string) [][]Span {
	l := lexerFor(path)
	if l == nil {
		return nil
	}
	total := 0
	for _, s := range lines {
		total += len(s) + 1
	}
	if total > MaxBytes {
		return nil
	}
	text := strings.Join(lines, "\n") + "\n"
	it, err := l.Tokenise(nil, text)
	if err != nil {
		return nil
	}
	out := make([][]Span, len(lines))
	line, col := 0, 0
	for tok := it(); tok != chroma.EOF; tok = it() {
		class := classOf(tok.Type)
		v := tok.Value
		for len(v) > 0 && line < len(lines) {
			nl := strings.IndexByte(v, '\n')
			part := v
			if nl >= 0 {
				part = v[:nl]
			}
			if len(part) > 0 {
				end := min(col+len(part), len(lines[line]))
				if end > col && class != Plain {
					spans := out[line]
					if n := len(spans); n > 0 && spans[n-1].Class == class && spans[n-1].End == col {
						spans[n-1].End = end
					} else {
						spans = append(spans, Span{Start: col, End: end, Class: class})
					}
					out[line] = spans
				}
				col += len(part)
			}
			if nl < 0 {
				break
			}
			v = v[nl+1:]
			line, col = line+1, 0
		}
	}
	return out
}

func classOf(t chroma.TokenType) Class {
	switch {
	case t.InCategory(chroma.Comment):
		if t.InSubCategory(chroma.CommentPreproc) {
			return Meta
		}
		return Comment
	case t.InCategory(chroma.Keyword):
		if t == chroma.KeywordType {
			return Type
		}
		return Keyword
	case t.InCategory(chroma.LiteralString):
		return String
	case t.InCategory(chroma.LiteralNumber):
		return Number
	case t == chroma.NameFunction || t == chroma.NameFunctionMagic:
		return Function
	case t == chroma.NameClass || t == chroma.NameBuiltin || t == chroma.NameNamespace || t == chroma.KeywordType:
		return Type
	case t == chroma.NameDecorator || t == chroma.NameAttribute || t == chroma.NameTag:
		return Meta
	case t.InCategory(chroma.Operator):
		return Operator
	}
	return Plain
}
