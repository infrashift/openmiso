// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package hcl2cue converts HCL version 1 text to CUE text. Phase 5 uses it to
// change the HCL text of the tests and the fixtures to CUE (ADR-0007). It is
// in the tools module, so the main module does not import HCL for it.
//
// The rules of the conversion follow the HCL decoder of Consul 1.16.3:
//
//   - "key = value" and "key { ... }" become "key: value".
//   - "key "a" "b" { ... }" becomes "key: a: b: { ... }".
//   - Two or more items with the same path become a list, because the HCL
//     decoder makes a list of maps for them.
//   - The converter keeps the order of the keys and the comments before an
//     item.
package hcl2cue

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"cuelang.org/go/cue/format"
	"github.com/hashicorp/hcl/hcl/ast"
	"github.com/hashicorp/hcl/hcl/parser"
	"github.com/hashicorp/hcl/hcl/token"
)

// maxDepth is the maximum depth of nested objects and lists.
const maxDepth = 64

// Convert returns the CUE text of the HCL text src.
func Convert(src string) (string, error) {
	file, err := parser.Parse([]byte(src))
	if err != nil {
		return "", fmt.Errorf("parse the HCL: %w", err)
	}
	list, ok := file.Node.(*ast.ObjectList)
	if !ok {
		return "", errors.New("the HCL file has no object list")
	}
	var b strings.Builder
	if err := writeFields(&b, list, 0); err != nil {
		return "", err
	}
	out, err := format.Source([]byte(b.String()))
	if err != nil {
		return "", fmt.Errorf("format the CUE: %w\n%s", err, b.String())
	}
	body := string(out)
	if strings.TrimSpace(body) == "" {
		body = ""
	}
	return withHeader(fileHeader(src, len(list.Items) == 0), body), nil
}

// fileHeader returns the comment lines at the start of the HCL text src, as
// CUE comments. The HCL parser does not attach a comment block when a blank
// line is between it and the first item. Convert keeps such a block here,
// for example the copyright lines. A block with no blank line after it
// is a lead comment of the first item, and the tree keeps it. With all, the
// text has no items, and fileHeader returns each comment line.
func fileHeader(src string, all bool) []string {
	var header, block []string
	for _, line := range strings.Split(src, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "":
			header = append(header, block...)
			block = nil
		case strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//"):
			block = append(block, cueComment(t))
		default:
			return header
		}
	}
	if all {
		header = append(header, block...)
	}
	return header
}

// withHeader returns the CUE text body with the comment lines header first.
func withHeader(header []string, body string) string {
	if len(header) == 0 {
		return body
	}
	text := strings.Join(header, "\n") + "\n"
	if body == "" {
		return text
	}
	return text + "\n" + body
}

// node is a field of the converted tree. A field has a value, children or
// two or more values (a list).
type node struct {
	label    string
	comments []string
	values   []ast.Node
	children []*node
}

// child returns the child with the label, or adds it.
func (n *node) child(label string) *node {
	for _, c := range n.children {
		if c.label == label {
			return c
		}
	}
	c := &node{label: label}
	n.children = append(n.children, c)
	return c
}

// tree makes the tree of fields of an object list. Items with the same path
// share a node.
func tree(list *ast.ObjectList) (*node, error) {
	root := &node{}
	for _, item := range list.Items {
		cur := root
		for i, key := range item.Keys {
			label, err := keyLabel(key)
			if err != nil {
				return nil, err
			}
			cur = cur.child(label)
			if i == 0 && item.LeadComment != nil {
				for _, c := range item.LeadComment.List {
					cur.comments = append(cur.comments, cueComment(c.Text))
				}
			}
		}
		cur.values = append(cur.values, item.Val)
	}
	return root, nil
}

// writeFields writes the fields of an object list.
//
// semscope: allow(NASA-P10-01) the HCL tree is finite and maxDepth stops the recursion
func writeFields(b *strings.Builder, list *ast.ObjectList, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("the HCL is more than %d levels deep", maxDepth)
	}
	root, err := tree(list)
	if err != nil {
		return err
	}
	return writeNodes(b, root.children, depth)
}

// writeNodes writes a field for each node.
//
// semscope: allow(NASA-P10-01) the HCL tree is finite and maxDepth stops the recursion
func writeNodes(b *strings.Builder, nodes []*node, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("the HCL is more than %d levels deep", maxDepth)
	}
	for _, n := range nodes {
		if err := expandObject(n); err != nil {
			return err
		}
		for _, c := range n.comments {
			b.WriteString(c + "\n")
		}
		b.WriteString(cueLabel(n.label) + ": ")
		// A struct with one field and no comment uses the short form
		// "a: b: c: value".
		for len(n.children) == 1 && len(n.values) == 0 && len(n.children[0].comments) == 0 {
			n = n.children[0]
			if err := expandObject(n); err != nil {
				return err
			}
			b.WriteString(cueLabel(n.label) + ": ")
		}
		switch {
		case len(n.children) > 0 && len(n.values) > 0:
			return fmt.Errorf("the key %q has a value and labeled blocks", n.label)
		case len(n.children) > 0:
			b.WriteString("{\n")
			if err := writeNodes(b, n.children, depth+1); err != nil {
				return err
			}
			b.WriteString("}\n")
		case len(n.values) == 1:
			if err := writeValue(b, n.values[0], depth+1); err != nil {
				return err
			}
			b.WriteString("\n")
		default:
			// The HCL decoder adds the elements of a list value and each
			// other value to one list.
			b.WriteString("[\n")
			for _, v := range listElems(n.values) {
				if err := writeValue(b, v, depth+1); err != nil {
					return err
				}
				b.WriteString(",\n")
			}
			b.WriteString("]\n")
		}
	}
	return nil
}

// expandObject changes a node with one object value and no children to a node
// with the fields of the object as children. Then the writer can use the
// short form for it.
func expandObject(n *node) error {
	if len(n.values) != 1 || len(n.children) != 0 {
		return nil
	}
	obj, ok := n.values[0].(*ast.ObjectType)
	if !ok {
		return nil
	}
	sub, err := tree(obj.List)
	if err != nil {
		return err
	}
	if len(sub.children) == 0 {
		return nil
	}
	n.values = nil
	n.children = sub.children
	return nil
}

// listElems returns the values, with each list value replaced by its
// elements.
func listElems(values []ast.Node) []ast.Node {
	var out []ast.Node
	for _, v := range values {
		if l, ok := v.(*ast.ListType); ok {
			out = append(out, l.List...)
			continue
		}
		out = append(out, v)
	}
	return out
}

// writeValue writes one HCL value.
//
// semscope: allow(NASA-P10-01) the HCL tree is finite and maxDepth stops the recursion
func writeValue(b *strings.Builder, v ast.Node, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("the HCL is more than %d levels deep", maxDepth)
	}
	switch v := v.(type) {
	case *ast.ObjectType:
		b.WriteString("{\n")
		if err := writeFields(b, v.List, depth+1); err != nil {
			return err
		}
		b.WriteString("}")
	case *ast.ListType:
		b.WriteString("[")
		for i, elem := range v.List {
			if i > 0 {
				b.WriteString(", ")
			}
			if err := writeValue(b, elem, depth+1); err != nil {
				return err
			}
		}
		b.WriteString("]")
	case *ast.LiteralType:
		lit, err := literal(v.Token)
		if err != nil {
			return err
		}
		b.WriteString(lit)
	default:
		return fmt.Errorf("unknown HCL node %T", v)
	}
	return nil
}

// literal returns the CUE text of an HCL literal.
func literal(tok token.Token) (string, error) {
	switch tok.Type {
	case token.NUMBER, token.FLOAT:
		return tok.Text, nil
	case token.BOOL:
		return tok.Text, nil
	case token.STRING, token.HEREDOC:
		s, ok := tok.Value().(string)
		if !ok {
			return "", fmt.Errorf("the string %s has no value", tok.Text)
		}
		return cueString(s), nil
	default:
		return "", fmt.Errorf("unknown HCL literal %s", tok.Text)
	}
}

// keyLabel returns the text of an HCL key.
func keyLabel(key *ast.ObjectKey) (string, error) {
	if key.Token.Type == token.STRING {
		s, ok := key.Token.Value().(string)
		if !ok {
			return "", fmt.Errorf("the key %s has no value", key.Token.Text)
		}
		return s, nil
	}
	return key.Token.Text, nil
}

// cueLabel returns a CUE label. It adds quotes when CUE needs them.
func cueLabel(s string) string {
	if isIdent(s) && !isKeyword(s) {
		return s
	}
	return cueString(s)
}

// isIdent reports whether CUE accepts s as a label without quotes: a letter,
// then letters, digits and underscores.
func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		letter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		digit := r >= '0' && r <= '9'
		if !letter && (i == 0 || (!digit && r != '_')) {
			return false
		}
	}
	return true
}

// isKeyword reports whether CUE reserves the identifier s.
func isKeyword(s string) bool {
	switch s {
	case "package", "import", "for", "in", "if", "let", "true", "false", "null", "func":
		return true
	}
	return false
}

// cueString returns a CUE string literal. The escapes of Go and CUE are the
// same for the text of the tests. strconv.Quote writes a backslash before "("
// as "\\(". So CUE does not see the start of an expression in the string.
func cueString(s string) string {
	return strconv.Quote(s)
}

// cueComment returns a CUE comment for an HCL comment.
func cueComment(text string) string {
	switch {
	case strings.HasPrefix(text, "#"):
		return "//" + strings.TrimPrefix(text, "#")
	case strings.HasPrefix(text, "/*"):
		body := strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
		lines := strings.Split(strings.TrimSpace(body), "\n")
		for i, l := range lines {
			lines[i] = "// " + strings.TrimSpace(l)
		}
		return strings.Join(lines, "\n")
	default:
		return text
	}
}
