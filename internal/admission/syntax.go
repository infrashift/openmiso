// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"errors"
	"fmt"
	"regexp/syntax"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/literal"
	"cuelang.org/go/cue/token"
)

const (
	fieldKey   = "key"
	fieldValue = "value"
	fieldFlags = "flags"

	// maxSyntaxDepth is the maximum depth of the conditions and the
	// expressions of a constraint.
	maxSyntaxDepth = 32

	// maxAlternatives is the maximum number of alternatives in a constraint.
	maxAlternatives = 128

	// maxRegexpSize is the maximum number of instructions of all the regular
	// expressions of a constraint. The time to compare a value increases
	// with the number of instructions and the length of the value.
	maxRegexpSize = 1000
)

// syntaxChecker counts the parts of a constraint that use much time.
type syntaxChecker struct {
	alternatives int
	regexpSize   int
}

// checkSyntax refuses each part of CUE that is not in the permitted part. The
// permitted part has the three fields of a write, if conditions, comparisons,
// and alternatives of literals. It has no loop, no import, no arithmetic and no
// new field, so the time of a check has a limit.
func checkSyntax(file *ast.File) error {
	checker := &syntaxChecker{}
	return checker.checkDecls(file.Decls, 0)
}

// checkDecls checks the declarations of the file or of the body of a condition.
//
// semscope: allow(NASA-P10-01) maxSyntaxDepth stops the recursion
func (c *syntaxChecker) checkDecls(decls []ast.Decl, depth int) error {
	if depth > maxSyntaxDepth {
		return errors.New("the constraint has too many levels")
	}
	for _, decl := range decls {
		var err error
		switch d := decl.(type) {
		case *ast.CommentGroup:
			// A comment has no effect.
		case *ast.Field:
			err = c.checkField(d, depth)
		case *ast.Comprehension:
			err = c.checkCondition(d, depth)
		default:
			err = refused(decl)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// checkField checks a constraint of one field of the write.
func (c *syntaxChecker) checkField(f *ast.Field, depth int) error {
	name, ok := f.Label.(*ast.Ident)
	if !ok || !isWriteField(name.Name) || f.Alias != nil || f.Constraint != token.ILLEGAL || len(f.Attrs) > 0 {
		return fmt.Errorf("%s: a constraint has only the fields key, value and flags", f.Pos())
	}
	return c.checkExpr(f.Value, depth+1)
}

// checkCondition checks an if condition and its body.
//
// semscope: allow(NASA-P10-01) maxSyntaxDepth stops the recursion
func (c *syntaxChecker) checkCondition(comp *ast.Comprehension, depth int) error {
	for _, clause := range comp.Clauses {
		condition, ok := clause.(*ast.IfClause)
		if !ok {
			return refused(clause)
		}
		if err := c.checkExpr(condition.Condition, depth+1); err != nil {
			return err
		}
	}
	body, ok := comp.Value.(*ast.StructLit)
	if !ok || comp.Fallback != nil {
		return refused(comp)
	}
	return c.checkDecls(body.Elts, depth+1)
}

// checkExpr checks an expression.
//
// semscope: allow(NASA-P10-01) maxSyntaxDepth stops the recursion
func (c *syntaxChecker) checkExpr(expr ast.Expr, depth int) error {
	if depth > maxSyntaxDepth {
		return errors.New("the constraint has too many levels")
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		return checkLiteral(e)
	case *ast.Ident:
		if isWriteField(e.Name) || isTypeName(e.Name) {
			return nil
		}
		return fmt.Errorf("%s: a constraint cannot use the name %q", e.Pos(), e.Name)
	case *ast.ParenExpr:
		return c.checkExpr(e.X, depth+1)
	case *ast.UnaryExpr:
		switch e.Op {
		case token.MUL:
			return refused(e)
		case token.MAT, token.NMAT:
			return c.checkRegexp(e.X)
		default:
			return c.checkExpr(e.X, depth+1)
		}
	case *ast.BinaryExpr:
		return c.checkBinary(e, depth)
	default:
		return refused(expr)
	}
}

// checkBinary checks an expression with two operands. An expression such as
// a | b | c has one more level for each operand, so a loop goes down the left
// side.
//
// semscope: allow(NASA-P10-01) maxSyntaxDepth stops the recursion
func (c *syntaxChecker) checkBinary(e *ast.BinaryExpr, depth int) error {
	operator := e.Op
	check := c.checkExpr
	switch operator {
	case token.MAT, token.NMAT:
		if err := c.checkRegexp(e.Y); err != nil {
			return err
		}
		return c.checkExpr(e.X, depth+1)
	case token.OR:
		check = c.checkAlternative
	case token.AND, token.LAND, token.LOR, token.EQL, token.NEQ, token.LSS, token.LEQ,
		token.GTR, token.GEQ:
	default:
		return refused(e)
	}
	left := e
	for range maxConstraintBytes {
		if err := check(left.Y, depth+1); err != nil {
			return err
		}
		next, ok := left.X.(*ast.BinaryExpr)
		if !ok || next.Op != operator {
			return check(left.X, depth+1)
		}
		left = next
	}
	return refused(e)
}

// checkAlternative accepts only a literal. CUE keeps each group of other
// alternatives, so the number of groups grows by powers of two.
func (c *syntaxChecker) checkAlternative(expr ast.Expr, _ int) error {
	c.alternatives++
	if c.alternatives > maxAlternatives {
		return fmt.Errorf("%s: the constraint has more than %d alternatives", expr.Pos(), maxAlternatives)
	}
	lit, ok := expr.(*ast.BasicLit)
	if !ok {
		return fmt.Errorf("%s: an alternative must be a literal; use a regular expression for other alternatives", expr.Pos())
	}
	return checkLiteral(lit)
}

// checkLiteral accepts a string or an integer. A number such as 1e999999999
// uses much memory.
func checkLiteral(lit *ast.BasicLit) error {
	if lit.Kind != token.STRING && lit.Kind != token.INT {
		return fmt.Errorf("%s: a literal must be a string or an integer", lit.Pos())
	}
	return nil
}

// checkRegexp accepts a regular expression that is a literal. If it is a field
// of the write, the writer could select it.
func (c *syntaxChecker) checkRegexp(expr ast.Expr) error {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return fmt.Errorf("%s: a regular expression must be a string literal", expr.Pos())
	}
	text, err := literal.Unquote(lit.Value)
	if err != nil {
		return fmt.Errorf("%s: %w", expr.Pos(), err)
	}
	re, err := syntax.Parse(text, syntax.Perl)
	if err != nil {
		return fmt.Errorf("%s: %w", expr.Pos(), err)
	}
	program, err := syntax.Compile(re.Simplify())
	if err != nil {
		return fmt.Errorf("%s: %w", expr.Pos(), err)
	}
	c.regexpSize += len(program.Inst)
	if c.regexpSize > maxRegexpSize {
		return fmt.Errorf("%s: the regular expressions of the constraint are too large", expr.Pos())
	}
	return nil
}

func isWriteField(name string) bool {
	return name == fieldKey || name == fieldValue || name == fieldFlags
}

func isTypeName(name string) bool {
	return name == "string" || name == "int" || name == "uint64"
}

func refused(node ast.Node) error {
	return fmt.Errorf("%s: a constraint cannot use this part of CUE", node.Pos())
}
