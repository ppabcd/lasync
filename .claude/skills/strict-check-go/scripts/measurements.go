package main

// The size measurements of the standard (strict-code-rules) for one Go file, on the AST:
// KR001 file over 300 lines, KR002 function body over 30, KR003 nesting deeper than 2, KR005 more
// than 3 parameters. Naming (KR004) is judged in naming.go.

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

const (
	maxFileLines     = 300
	maxFunctionLines = 30
	maxNestingDepth  = 2
	maxParameters    = 3
)

var (
	implicitParameterTypes = map[string]bool{
		"context.Context": true, "*testing.T": true, "*testing.B": true, "*testing.F": true, "testing.TB": true,
	}
)

type finding struct {
	line    int
	rule    string
	message string
}

type fileAnalysis struct {
	files *token.FileSet
	found []finding
}

func analyseFile(files *token.FileSet, parsed *ast.File, lineCount int) []finding {
	analysis := &fileAnalysis{files: files}
	if lineCount > maxFileLines {
		analysis.add(1, "KR001", fmt.Sprintf("%d lines (max %d)", lineCount, maxFileLines))
	}
	ast.Inspect(parsed, analysis.visit)
	return analysis.found
}

func (analysis *fileAnalysis) add(line int, rule, message string) {
	analysis.found = append(analysis.found, finding{line: line, rule: rule, message: message})
}

func (analysis *fileAnalysis) addAll(findings []finding) {
	analysis.found = append(analysis.found, findings...)
}

func (analysis *fileAnalysis) named(identifier *ast.Ident) namedAt {
	return namedAt{name: identifier.Name, line: analysis.lineOf(identifier.Pos())}
}

func (analysis *fileAnalysis) visit(node ast.Node) bool {
	switch declaration := node.(type) {
	case *ast.TypeSpec:
		analysis.addAll(namesOfType(analysis.named(declaration.Name)))
	case *ast.FuncDecl:
		analysis.addAll(namesOfFunction(analysis.named(declaration.Name)))
		analysis.checkFunction(declaration.Name.Name, declaration.Type, declaration.Body)
	case *ast.FuncLit:
		analysis.checkFunction("func literal", declaration.Type, declaration.Body)
	}
	return true
}

func (analysis *fileAnalysis) checkFunction(name string, signature *ast.FuncType, body *ast.BlockStmt) {
	if body == nil {
		return
	}
	line := analysis.files.Position(body.Lbrace).Line
	measured := []struct {
		rule, unit   string
		value, limit int
	}{
		{"KR002", "lines long", analysis.bodyLength(body), maxFunctionLines},
		{"KR003", "levels deep", deepestNesting(body.List, 0), maxNestingDepth},
		{"KR005", "parameters", parameterCount(name, signature), maxParameters},
	}
	for _, measure := range measured {
		if measure.value > measure.limit {
			analysis.add(line, measure.rule, fmt.Sprintf("%s: %d %s (max %d)", name, measure.value, measure.unit, measure.limit))
		}
	}
}

// bodyLength counts the lines between the braces, minus the function literals inside it: each of
// those is measured on its own.
func (analysis *fileAnalysis) bodyLength(body *ast.BlockStmt) int {
	span := analysis.lineOf(body.Rbrace) - analysis.lineOf(body.Lbrace) - 1
	nested := 0
	ast.Inspect(body, func(node ast.Node) bool {
		literal, isLiteral := node.(*ast.FuncLit)
		if isLiteral {
			nested += analysis.lineOf(literal.End()) - analysis.lineOf(literal.Pos()) + 1
		}
		return !isLiteral
	})
	return span - nested
}

func (analysis *fileAnalysis) lineOf(position token.Pos) int {
	return analysis.files.Position(position).Line
}

func deepestNesting(statements []ast.Stmt, depth int) int {
	deepest := depth
	for _, statement := range statements {
		deepest = max(deepest, statementDepth(statement, depth))
	}
	return deepest
}

// statementDepth charges `else if` the depth of the `if` it continues: it reads flat on screen.
func statementDepth(statement ast.Stmt, depth int) int {
	inner := depth + 1
	switch node := statement.(type) {
	case *ast.IfStmt:
		return max(deepestNesting(node.Body.List, inner), elseDepth(node.Else, depth))
	case *ast.ForStmt:
		return deepestNesting(node.Body.List, inner)
	case *ast.RangeStmt:
		return deepestNesting(node.Body.List, inner)
	case *ast.SwitchStmt:
		return clausesDepth(node.Body, inner)
	case *ast.TypeSwitchStmt:
		return clausesDepth(node.Body, inner)
	case *ast.SelectStmt:
		return clausesDepth(node.Body, inner)
	case *ast.BlockStmt:
		return deepestNesting(node.List, depth)
	case *ast.LabeledStmt:
		return statementDepth(node.Stmt, depth)
	}
	return depth
}

func elseDepth(branch ast.Stmt, depth int) int {
	switch node := branch.(type) {
	case *ast.IfStmt:
		return statementDepth(node, depth)
	case *ast.BlockStmt:
		return deepestNesting(node.List, depth+1)
	}
	return depth
}

func clausesDepth(body *ast.BlockStmt, inner int) int {
	deepest := inner
	for _, clause := range body.List {
		switch node := clause.(type) {
		case *ast.CaseClause:
			deepest = max(deepest, deepestNesting(node.Body, inner))
		case *ast.CommClause:
			deepest = max(deepest, deepestNesting(node.Body, inner))
		}
	}
	return deepest
}

// parameterCount leaves out constructors (New...), whose parameters are injected dependencies, and
// the plumbing Go passes first by convention (context.Context, *testing.T), as Python leaves out self.
func parameterCount(name string, signature *ast.FuncType) int {
	if strings.HasPrefix(name, "New") || signature.Params == nil {
		return 0
	}
	count := 0
	for _, field := range signature.Params.List {
		if !implicitParameterTypes[types.ExprString(field.Type)] {
			count += max(len(field.Names), 1)
		}
	}
	return count
}
