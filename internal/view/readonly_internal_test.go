package view

import (
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/stencil-hq/tern/sdk/go/tern/ui"
)

func TestTheAttachmentMenusUnlinkRowIsDisabledOnAReadOnlyConnection(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		found := false
		for _, entry := range attachmentMenu("a", "row", model.Attachment{Name: "shot.png"}, readOnly) {
			item, ok := entry.(ui.MenuItem)
			if !ok {
				continue
			}
			unlink := item.Label == "Unlink…"
			found = found || unlink
			if disabled := item.Disabled != (ui.Disabled{}); disabled != (readOnly && unlink) {
				t.Errorf("read-only %v: row %q disabled %v", readOnly, item.Label, disabled)
			}
		}
		if !found {
			t.Fatal("the menu has no Unlink row")
		}
	}
}
