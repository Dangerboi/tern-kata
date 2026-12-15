package data

import (
	"context"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

func TestNotifyOnUnblockWritesTheFlagAndItsRemovalWithoutAnUndoEntry(t *testing.T) {
	f := newUndoFixture(t)
	uid := f.issue("Waiting")

	if rec := f.field(uid, model.NotifyOnUnblockAction, "on"); rec.Entry != nil || rec.Boundary != "" {
		t.Fatalf("the write recorded an Undo change: %+v", rec)
	}
	if v, ok := f.detail(uid).Issue.Metadata[model.NotifyOnUnblockKey].(bool); !ok || !v {
		t.Fatalf("metadata after on: %v", f.detail(uid).Issue.Metadata)
	}

	f.rival(uid, func(c *Client) {
		again, err := c.writeField(context.Background(), model.WriteField{UID: uid, ProjectID: f.project.ID, Actor: "tester", Action: model.NotifyOnUnblockAction, Value: "on"})
		if err != nil || again.Changed {
			t.Fatalf("a second on: changed=%v err=%v", again.Changed, err)
		}
	})

	f.field(uid, model.NotifyOnUnblockAction, "off")
	if v, present := f.detail(uid).Issue.Metadata[model.NotifyOnUnblockKey]; present {
		t.Fatalf("the key is still there after off: %v", v)
	}
}
