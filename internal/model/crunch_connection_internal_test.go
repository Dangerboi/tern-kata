package model

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// An answer about Crunch that a daemon switch overtook carries the old daemon's runs, and must change nothing.
func TestEveryCrunchAnswerOfADaemonLeftIsDropped(t *testing.T) {
	answers := []Msg{CrunchStarted{}, CrunchStateSet{}, CrunchSettled{}, CrunchDriven{}, CrunchLoaded{}, CrunchPreviewed{}}
	// CrunchLeadAnswered goes to the crunch-lead command and never to the Pane.
	known := []string{"CrunchLeadAnswered"}
	for _, msg := range answers {
		name := reflect.TypeOf(msg).Name()
		known = append(known, name)
		if _, ok := reflect.TypeOf(msg).FieldByName("Connection"); !ok {
			t.Errorf("%s carries no Connection", name)
			continue
		}
		for connection, stale := range map[int]bool{1: true, 2: false} {
			v := reflect.New(reflect.TypeOf(msg)).Elem()
			v.FieldByName("Connection").SetInt(int64(connection))
			if got := staleConnection(Model{Connection: 2}, v.Interface().(Msg)); got != stale {
				t.Errorf("%s of connection %d on connection 2: stale %v", name, connection, got)
			}
		}
	}
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".go") || strings.HasSuffix(file.Name(), "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			method, ok := decl.(*ast.FuncDecl)
			if !ok || method.Recv == nil || method.Name.Name != "msg" {
				continue
			}
			// The Msg-suffixed messages are the person's input, not an answer.
			if of, ok := method.Recv.List[0].Type.(*ast.Ident); ok && strings.HasPrefix(of.Name, "Crunch") &&
				!strings.HasSuffix(of.Name, "Msg") && !slices.Contains(known, of.Name) {
				t.Errorf("%s is a Crunch answer this test does not check for its Connection", of.Name)
			}
		}
	}
}
