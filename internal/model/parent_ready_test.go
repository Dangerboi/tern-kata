package model_test

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestClosingTheLastOpenChildRaisesAToastThatOpensTheParent(t *testing.T) {
	m := model.Model{CloseForm: model.CloseFormState{Open: true, Saving: true, UID: "child"}}
	ready := &model.ParentReady{UID: "p", QualifiedID: "work#ab12", Title: "Ship it"}
	m, cmds := model.Update(m, model.CloseResultMsg{UID: "child", Record: model.WriteRecord{ParentReady: ready}})
	if m.Toast == nil || m.Toast.Text != "work#ab12 Ship it has no open children left." || m.Toast.Label != "Open" || m.Toast.Ref != "work/ab12" {
		t.Fatalf("toast = %+v", m.Toast)
	}
	if _, ok := agentCmd[model.WaitToast](cmds); !ok {
		t.Fatalf("cmds %#v hold no WaitToast", cmds)
	}
}

func TestClosingAChildWhoseParentStaysBusyRaisesNoToast(t *testing.T) {
	m := model.Model{CloseForm: model.CloseFormState{Open: true, Saving: true, UID: "child"}}
	m, _ = model.Update(m, model.CloseResultMsg{UID: "child"})
	if m.Toast != nil {
		t.Fatalf("toast = %+v", m.Toast)
	}
}
