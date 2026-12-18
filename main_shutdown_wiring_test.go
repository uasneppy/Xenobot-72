package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// endsInEmptySelect reports whether the last statement of block is `select {}`.
func endsInEmptySelect(block *ast.BlockStmt) bool {
	if block == nil || len(block.List) == 0 {
		return false
	}
	sel, ok := block.List[len(block.List)-1].(*ast.SelectStmt)
	return ok && sel.Body != nil && len(sel.Body.List) == 0
}

// TestMainBlocksUntilShutdownManagerExits pins the wiring of main's two modes: both branches
// end in `select {}`, so only the shutdown manager ends the process, after every handler ran.
// Polling mode used to block on updater.Idle(), which updater.Stop() releases: the updater stop
// handler runs first in LIFO order, so main returned and the process exited before the drains,
// the users async writes and the database close.
func TestMainBlocksUntilShutdownManagerExits(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}

	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Idle" {
			t.Errorf("main.go calls .Idle(): updater.Stop() releases it, so main would return before the shutdown handlers finish")
		}
		return true
	})

	var mainFunc *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "main" {
			mainFunc = fn
		}
	}
	if mainFunc == nil || mainFunc.Body == nil || len(mainFunc.Body.List) == 0 {
		t.Fatal("main.go has no func main with a body")
	}

	modes, ok := mainFunc.Body.List[len(mainFunc.Body.List)-1].(*ast.IfStmt)
	if !ok {
		t.Fatalf("the last statement of main is %T, want the webhook/polling if statement", mainFunc.Body.List[len(mainFunc.Body.List)-1])
	}
	polling, ok := modes.Else.(*ast.BlockStmt)
	if !ok {
		t.Fatalf("the else of main's last if statement is %T, want the polling block", modes.Else)
	}
	if !endsInEmptySelect(modes.Body) {
		t.Error("the webhook branch of main does not end in `select {}`")
	}
	if !endsInEmptySelect(polling) {
		t.Error("the polling branch of main does not end in `select {}`")
	}
}
