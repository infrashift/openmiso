// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package hcl2cue

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Site selects the string literals that hold HCL.
type Site struct {
	// Fields are the names of struct fields, for example "Rules" or "HCL".
	Fields []string
	// Calls are the names of functions. The argument at ArgIndex holds HCL,
	// for example NewTestAgent(t, hcl).
	Calls []string
	// ArgIndex is the index of the HCL argument of a call in Calls.
	ArgIndex int
	// Match selects each string literal, or fmt.Sprintf format, whose text
	// it matches. It is nil when only Fields and Calls select literals.
	Match *regexp.Regexp
	// Skip excludes each literal whose text it matches. When it is nil, the
	// rewriter excludes no literal.
	Skip *regexp.Regexp
}

// Problem is a literal that the rewriter did not change.
type Problem struct {
	Line int
	Err  error
}

// Result is the result of a rewrite of one Go file.
type Result struct {
	Source   []byte
	Changed  int
	Problems []Problem
}

// edit replaces the bytes from start to end.
type edit struct {
	start, end int
	text       string
}

// rewriter keeps the state of the rewrite of one file.
type rewriter struct {
	src      []byte
	fset     *token.FileSet
	site     Site
	fields   map[string]bool
	calls    map[string]bool
	done     map[token.Pos]bool
	edits    []edit
	problems []Problem
}

// Rewrite changes the HCL string literals of a Go file to CUE.
func Rewrite(filename string, src []byte, site Site) (Result, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, parser.ParseComments)
	if err != nil {
		return Result{}, err
	}
	r := &rewriter{
		src: src, fset: fset, site: site,
		fields: map[string]bool{}, calls: map[string]bool{}, done: map[token.Pos]bool{},
	}
	for _, f := range site.Fields {
		r.fields[f] = true
	}
	for _, c := range site.Calls {
		r.calls[c] = true
	}
	ast.Inspect(file, r.visit)

	sort.Slice(r.edits, func(i, j int) bool { return r.edits[i].start > r.edits[j].start })
	out := append([]byte(nil), src...)
	for _, e := range r.edits {
		out = append(out[:e.start], append([]byte(e.text), out[e.end:]...)...)
	}
	return Result{Source: out, Changed: len(r.edits), Problems: r.problems}, nil
}

// visit changes the HCL literal of the node n, if the site selects it.
func (r *rewriter) visit(n ast.Node) bool {
	expr := r.selected(n)
	if expr == nil {
		return true
	}
	lit, template := hclLiteral(expr)
	if lit == nil || r.done[lit.Pos()] {
		return true
	}
	r.done[lit.Pos()] = true
	if r.site.Skip != nil {
		if value, err := strconv.Unquote(lit.Value); err == nil && r.site.Skip.MatchString(value) {
			return true
		}
	}
	text, err := convertLiteral(r.src, r.fset, lit, template)
	if err != nil {
		r.problems = append(r.problems, Problem{Line: r.fset.Position(lit.Pos()).Line, Err: err})
		return true
	}
	if text != "" {
		r.edits = append(r.edits, edit{
			start: r.fset.Position(lit.Pos()).Offset,
			end:   r.fset.Position(lit.End()).Offset,
			text:  text,
		})
	}
	return true
}

// selected returns the expression of n that holds HCL, or nil.
func (r *rewriter) selected(n ast.Node) ast.Expr {
	switch n := n.(type) {
	case *ast.KeyValueExpr:
		if id, ok := n.Key.(*ast.Ident); ok && r.fields[id.Name] {
			return n.Value
		}
	case *ast.CallExpr:
		if r.calls[callName(n)] && len(n.Args) > r.site.ArgIndex {
			return n.Args[r.site.ArgIndex]
		}
	}
	if r.site.Match == nil {
		return nil
	}
	e, ok := n.(ast.Expr)
	if !ok {
		return nil
	}
	lit, template := hclLiteral(e)
	if lit == nil || r.done[lit.Pos()] {
		return nil
	}
	value, err := strconv.Unquote(lit.Value)
	if err == nil && r.site.Match.MatchString(value) && (template || n == ast.Node(lit)) {
		return e
	}
	return nil
}

// callName returns the name of the called function, without the package or
// the receiver.
func callName(c *ast.CallExpr) string {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}

// hclLiteral returns the string literal of an expression, or of the format
// argument of fmt.Sprintf. template is true for a format string.
func hclLiteral(expr ast.Expr) (*ast.BasicLit, bool) {
	if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		return lit, false
	}
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) == 0 {
		return nil, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Sprintf" {
		return nil, false
	}
	if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
		return lit, true
	}
	return nil, false
}

// convertLiteral returns the Go literal of the CUE text, or "" when the
// literal has no HCL to change.
func convertLiteral(src []byte, fset *token.FileSet, lit *ast.BasicLit, template bool) (string, error) {
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(value) == "" || (!template && json.Valid([]byte(value))) {
		// JSON is CUE, so the literal needs no change.
		return "", nil
	}

	hcl, verbs := protectVerbs(value, template)
	cue, err := Convert(hcl)
	if err != nil {
		return "", err
	}
	cue = restoreVerbs(cue, verbs)

	indent := literalIndent(src, fset, lit)
	return goLiteral(value, cue, indent), nil
}

// protectVerbs replaces each fmt verb with a token that HCL accepts. A verb
// outside a quoted string gets quotes, so it is an HCL string value.
func protectVerbs(s string, template bool) (string, []string) {
	if !template {
		return s, nil
	}
	verbRe := regexp.MustCompile(`%[-+# 0-9.*]*[a-zA-Z%]`)
	var verbs []string
	var b strings.Builder
	inQuote := false
	for i := 0; i < len(s); {
		switch {
		case s[i] == '"' && (i == 0 || s[i-1] != '\\'):
			inQuote = !inQuote
			b.WriteByte(s[i])
			i++
		case s[i] == '%':
			loc := verbRe.FindStringIndex(s[i:])
			if loc == nil || loc[0] != 0 {
				b.WriteByte(s[i])
				i++
				continue
			}
			verb := s[i : i+loc[1]]
			tok := fmt.Sprintf("__V%d__", len(verbs))
			verbs = append(verbs, verb)
			if inQuote {
				b.WriteString(tok)
			} else {
				b.WriteString(`"` + tok + `"`)
				verbs[len(verbs)-1] = "\x00" + verb // the verb was outside quotes
			}
			i += loc[1]
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String(), verbs
}

// restoreVerbs puts the fmt verbs back.
func restoreVerbs(s string, verbs []string) string {
	for i := len(verbs) - 1; i >= 0; i-- {
		tok := fmt.Sprintf("__V%d__", i)
		verb := verbs[i]
		if strings.HasPrefix(verb, "\x00") {
			s = strings.ReplaceAll(s, `"`+tok+`"`, verb[1:])
			continue
		}
		s = strings.ReplaceAll(s, tok, verb)
	}
	return s
}

// literalIndent returns the indent of the line of the literal.
func literalIndent(src []byte, fset *token.FileSet, lit *ast.BasicLit) string {
	off := fset.Position(lit.Pos()).Offset
	start := bytes.LastIndexByte(src[:off], '\n') + 1
	line := src[start:off]
	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}

// goLiteral returns a Go string literal of the CUE text. A text with more than
// one line gets a raw string with an indent of one tab more than the line of
// the literal.
func goLiteral(orig, cue, indent string) string {
	cue = strings.TrimRight(cue, "\n")
	if !strings.Contains(cue, "\n") && !strings.Contains(orig, "\n") {
		if !strings.Contains(cue, "`") {
			return "`" + cue + "`"
		}
		return strconv.Quote(cue)
	}
	if strings.Contains(cue, "`") {
		return strconv.Quote(cue + "\n")
	}
	lines := strings.Split(cue, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = indent + "\t" + l
		}
	}
	return "`\n" + strings.Join(lines, "\n") + "\n" + indent + "`"
}

// RewriteText changes the HCL text in a file that is not Go, for example a
// shell script. The first group of re selects each HCL text. The CUE text
// gets the indent of the HCL text, and keeps the line break at the start
// and at the end.
func RewriteText(src []byte, re *regexp.Regexp) Result {
	var problems []Problem
	changed := 0
	out := re.ReplaceAllFunc(src, func(m []byte) []byte {
		sub := re.FindSubmatchIndex(m)
		if len(sub) < 4 || sub[2] < 0 {
			return m
		}
		body := string(m[sub[2]:sub[3]])
		cue, err := Convert(body)
		if err != nil {
			line := bytes.Count(src[:bytes.Index(src, m)], []byte("\n")) + 1
			problems = append(problems, Problem{Line: line, Err: err})
			return m
		}
		if strings.HasPrefix(body, "\n") {
			cue = "\n" + cue
		}
		if !strings.HasSuffix(body, "\n") {
			cue = strings.TrimRight(cue, "\n")
		}
		changed++
		return append(append(append([]byte(nil), m[:sub[2]]...), cue...), m[sub[3]:]...)
	})
	return Result{Source: out, Changed: changed, Problems: problems}
}
