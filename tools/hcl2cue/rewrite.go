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
	// ListKeys selects the CUE mode: the literals hold CUE, and the rewriter
	// changes them with ListKeys. It is nil in the HCL mode.
	ListKeys []string
	// MapKeys selects the CUE mode: the literals hold CUE, and the rewriter
	// changes them with MapKeys.
	MapKeys bool
	// Vars are the names of variables. The value of an assignment or a
	// declaration of one of them holds HCL.
	Vars []string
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
	vars     map[string]bool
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
		fields: map[string]bool{}, calls: map[string]bool{}, vars: map[string]bool{},
		done: map[token.Pos]bool{},
	}
	for _, v := range site.Vars {
		r.vars[v] = true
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
	for _, part := range elems(expr) {
		if join, ok := part.(*ast.BinaryExpr); ok && r.changeJoin(join) {
			continue
		}
		for _, p := range parts(part) {
			r.change(p)
		}
	}
	return true
}

// elems returns the elements of a composite literal, or the expression
// itself.
func elems(expr ast.Expr) []ast.Expr {
	expr = unwrapBytes(expr)
	if cl, ok := expr.(*ast.CompositeLit); ok {
		return cl.Elts
	}
	return []ast.Expr{expr}
}

// unwrapBytes returns the argument of a "[]byte(x)" conversion, or expr.
func unwrapBytes(expr ast.Expr) ast.Expr {
	call, ok := expr.(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return expr
	}
	arr, ok := call.Fun.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return expr
	}
	if id, ok := arr.Elt.(*ast.Ident); ok && id.Name == "byte" {
		return call.Args[0]
	}
	return expr
}

// changeJoin converts a "+" expression of string literals and other Go
// expressions as one HCL text. Each other expression gets a token in the
// HCL text, and the converter puts it back in the CUE text. It returns false
// when the expression has no literal, or when the text is not HCL.
func (r *rewriter) changeJoin(join *ast.BinaryExpr) bool {
	if join.Op != token.ADD {
		return false
	}
	ops := parts(join)
	head, mid, tail := splitEnds(ops)
	if len(mid) == 0 {
		return false
	}
	hcl, exprs, state := r.joinText(mid)
	switch state {
	case joinSkip:
		return false
	case joinStatement:
		// The expression is in the place of a statement. The HCL parser
		// reads a token there as a label, so the result is wrong. Leave
		// the whole join to a person.
		r.markDone(ops)
		r.problems = append(r.problems, Problem{
			Line: r.fset.Position(join.Pos()).Line,
			Err:  fmt.Errorf("a Go expression is in the place of a statement; change the text by hand"),
		})
		return true
	case joinOK:
	}
	cue, err := transform(hcl, &r.site)
	if err != nil || strings.Contains(cue, "`") || cue == hcl {
		return false
	}
	block := len(head) > 0 || len(tail) > 0
	text := joinLiteral(cue, exprs, literalIndent(r.src, r.fset, join), block)
	text = r.wrapEnds(head, text, tail)
	r.markDone(ops)
	r.edits = append(r.edits, edit{
		start: r.fset.Position(join.Pos()).Offset,
		end:   r.fset.Position(join.End()).Offset,
		text:  text,
	})
	return true
}

// splitEnds splits the operands of a "+" expression into 3 parts. The head
// is the Go expressions before the first string literal. The tail is the Go
// expressions after the last string literal. The converter keeps the head and
// the tail as they are.
func splitEnds(ops []ast.Expr) (head, mid, tail []ast.Expr) {
	first, last := -1, -1
	for i, op := range ops {
		if lit, ok := op.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return ops, nil, nil
	}
	return ops[:first], ops[first : last+1], ops[last+1:]
}

// wrapEnds puts the Go expressions head and tail back around the Go source
// text of the converted middle.
func (r *rewriter) wrapEnds(head []ast.Expr, text string, tail []ast.Expr) string {
	var b strings.Builder
	for _, e := range head {
		b.WriteString(r.exprText(e) + " + ")
	}
	b.WriteString(text)
	for _, e := range tail {
		b.WriteString(" + " + r.exprText(e))
	}
	return b.String()
}

// exprText returns the Go source text of expr.
func (r *rewriter) exprText(expr ast.Expr) string {
	return string(r.src[r.fset.Position(expr.Pos()).Offset:r.fset.Position(expr.End()).Offset])
}

// joinState is the result of joinText.
type joinState int

const (
	joinOK joinState = iota
	joinSkip
	joinStatement
)

// joinText returns the HCL text of the operands ops of a "+" expression. Each
// operand that is not a string literal gets a token in the text.
func (r *rewriter) joinText(ops []ast.Expr) (string, []joinExpr, joinState) {
	var hcl strings.Builder
	var exprs []joinExpr
	lits := 0
	for _, op := range ops {
		if lit, ok := op.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			value, err := strconv.Unquote(lit.Value)
			if err != nil {
				return "", nil, joinSkip
			}
			hcl.WriteString(value)
			lits++
			continue
		}
		tok := fmt.Sprintf("__G%d__", len(exprs))
		text := r.exprText(op)
		inQuote := strings.Count(hcl.String(), `"`)%2 == 1
		if !inQuote && !valuePosition(hcl.String()) && lits > 0 {
			return "", nil, joinStatement
		}
		if inQuote {
			hcl.WriteString(tok)
		} else {
			hcl.WriteString(`"` + tok + `"`)
		}
		exprs = append(exprs, joinExpr{tok: tok, text: text, inQuote: inQuote})
	}
	if lits == 0 || len(exprs) == 0 {
		return "", nil, joinSkip
	}
	return hcl.String(), exprs, joinOK
}

// joinLiteral returns the Go source of the CUE text cue, with each token of
// exprs changed back to its Go expression. With block, the text starts and
// ends with a new line, so it stays apart from the Go expressions around it.
func joinLiteral(cue string, exprs []joinExpr, indent string, block bool) string {
	cue = strings.TrimRight(cue, "\n")
	for _, e := range exprs {
		repl := "` + " + e.text + " + `"
		if e.inQuote {
			cue = strings.ReplaceAll(cue, e.tok, repl)
		} else {
			cue = strings.ReplaceAll(cue, `"`+e.tok+`"`, repl)
		}
	}
	var text string
	if block || strings.Contains(cue, "\n") {
		lines := strings.Split(cue, "\n")
		for i, l := range lines {
			if l != "" {
				lines[i] = indent + "\t" + l
			}
		}
		text = "`\n" + strings.Join(lines, "\n") + "\n" + indent + "`"
	} else {
		text = "`" + cue + "`"
	}
	text = strings.TrimPrefix(text, "`` + ")
	return strings.TrimSuffix(text, " + ``")
}

// markDone marks each operand of ops, so the rewriter does not change it
// again.
func (r *rewriter) markDone(ops []ast.Expr) {
	for _, op := range ops {
		r.done[op.Pos()] = true
	}
}

// valuePosition reports whether the HCL text before a Go expression ends at
// the place of a value: after "=", "[", "," or "(".
func valuePosition(before string) bool {
	t := strings.TrimRight(before, " \t\n")
	if t == "" {
		return false
	}
	return strings.ContainsRune("=[,(", rune(t[len(t)-1]))
}

// joinExpr is a Go expression in a "+" expression of HCL text.
type joinExpr struct {
	tok     string
	text    string
	inQuote bool
}

// parts returns the elements of a composite literal, the operands of a "+"
// expression, or the expression itself. A part can be a composite literal or
// a "+" expression too.
func parts(expr ast.Expr) []ast.Expr {
	var out []ast.Expr
	todo := []ast.Expr{expr}
	for len(todo) > 0 {
		e := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		switch x := e.(type) {
		case *ast.CompositeLit:
			for i := len(x.Elts) - 1; i >= 0; i-- {
				todo = append(todo, x.Elts[i])
			}
		case *ast.BinaryExpr:
			if x.Op != token.ADD {
				out = append(out, e)
				continue
			}
			todo = append(todo, x.Y, x.X)
		case *ast.ParenExpr:
			todo = append(todo, x.X)
		default:
			out = append(out, e)
		}
	}
	return out
}

// change converts the HCL literal of expr, if it has one.
func (r *rewriter) change(expr ast.Expr) {
	lit, template := hclLiteral(expr)
	if lit == nil || r.done[lit.Pos()] {
		return
	}
	r.done[lit.Pos()] = true
	if r.site.Skip != nil {
		if value, err := strconv.Unquote(lit.Value); err == nil && r.site.Skip.MatchString(value) {
			return
		}
	}
	text, err := convertLiteral(r.src, r.fset, lit, template, &r.site)
	if err != nil {
		r.problems = append(r.problems, Problem{Line: r.fset.Position(lit.Pos()).Line, Err: err})
		return
	}
	if text != "" {
		r.edits = append(r.edits, edit{
			start: r.fset.Position(lit.Pos()).Offset,
			end:   r.fset.Position(lit.End()).Offset,
			text:  text,
		})
	}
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
	case *ast.AssignStmt:
		if len(n.Lhs) == 1 && len(n.Rhs) == 1 {
			if id, ok := n.Lhs[0].(*ast.Ident); ok && r.vars[id.Name] {
				return n.Rhs[0]
			}
		}
	case *ast.ValueSpec:
		if len(n.Names) == 1 && len(n.Values) == 1 && r.vars[n.Names[0].Name] {
			return n.Values[0]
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
func convertLiteral(src []byte, fset *token.FileSet, lit *ast.BasicLit, template bool, site *Site) (string, error) {
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(value) == "" || (!template && json.Valid([]byte(value))) {
		// JSON is CUE, so the literal needs no change.
		return "", nil
	}

	hcl, verbs := protectVerbs(value, template)
	cue, err := transform(hcl, site)
	if err != nil {
		return "", err
	}
	if site.cueMode() && cue == hcl {
		return "", nil
	}
	cue = restoreVerbs(cue, verbs)

	indent := literalIndent(src, fset, lit)
	return goLiteral(value, cue, indent), nil
}

// transform returns the CUE text of the HCL text src. In the CUE mode
// (see Site.cueMode), src is CUE, and transform changes it with ListKeys and
// MapKeys.
func transform(src string, site *Site) (string, error) {
	if !site.cueMode() {
		return Convert(src)
	}
	out := src
	if site.ListKeys != nil {
		var err error
		if out, err = ListKeys(out, site.ListKeys); err != nil {
			return "", err
		}
	}
	if site.MapKeys {
		return MapKeys(out)
	}
	return out, nil
}

// cueMode reports whether the literals of the site hold CUE.
func (s *Site) cueMode() bool {
	return s.ListKeys != nil || s.MapKeys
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
func literalIndent(src []byte, fset *token.FileSet, lit ast.Node) string {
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
