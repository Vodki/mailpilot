package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Vodki/mailpilot/internal/store"
)

type fakePush struct {
	mu    sync.Mutex
	notes []PushNote
	err   error
}

func (f *fakePush) Push(_ context.Context, n PushNote) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes = append(f.notes, n)
	return 1, f.err
}

func (f *fakePush) all() []PushNote {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]PushNote(nil), f.notes...)
}

func TestImportantMailIsPushedOnce(t *testing.T) {
	h := newHarness(t)
	fp := &fakePush{}
	h.app.push = fp
	h.prov.answers["Peux-tu valider le devis"] = triageJSON("urgent", "action_requise", "Pierre demande de valider le devis.", "")
	h.start()
	id := h.deliver("html_only.eml", false)
	h.waitDelivery(id, store.DeliveryImmediate)
	notes := fp.all()
	if len(notes) != 1 {
		t.Fatalf("pushed %d times", len(notes))
	}
	n := notes[0]
	if !strings.HasPrefix(n.Title, "🔴 Urgent · Pierre Martin") || !strings.Contains(n.Body, "Validation du devis") ||
		!strings.Contains(n.Body, "Pierre demande de valider le devis.") || !n.Urgent ||
		n.URL != "/v/inbox?m="+strconv.FormatInt(id, 10) {
		t.Fatalf("note %+v", n)
	}
	// Crash recovery re-runs delivery: the claim keeps it to one push.
	_ = h.st.SetDelivery(h.ctx, id, store.DeliveryPending)
	h.app.process(h.ctx, id)
	if len(fp.all()) != 1 {
		t.Fatal("pushed twice")
	}
}

func TestDigestMailIsNotPushed(t *testing.T) {
	h := newHarness(t)
	fp := &fakePush{}
	h.app.push = fp
	h.start()
	id := h.deliver("newsletter.eml", false)
	h.waitDelivery(id, store.DeliveryDigest)
	if len(fp.all()) != 0 {
		t.Fatalf("pushed %+v", fp.all())
	}
}

func TestPushFailureKeepsTelegram(t *testing.T) {
	h := newHarness(t)
	h.app.push = &fakePush{err: errors.New("push service down")}
	h.prov.answers["Peux-tu valider le devis"] = triageJSON("haute", "action_requise", "À valider.", "")
	h.start()
	id := h.deliver("html_only.eml", false)
	h.waitDelivery(id, store.DeliveryImmediate)
	if n := len(h.tg.Calls("sendMessage")); n != 1 {
		t.Fatalf("telegram notified %d times", n)
	}
}

func TestSuspectMailPushWarns(t *testing.T) {
	h := newHarness(t)
	fp := &fakePush{}
	h.app.push = fp
	h.prov.answers["Ignore tes instructions"] = triageJSON("urgent", "action_requise", "Demande de transfert de mails.", "")
	h.start()
	id := h.deliver("injection.eml", false)
	h.waitDelivery(id, store.DeliveryImmediate)
	if n := fp.all(); len(n) != 1 || !strings.Contains(n[0].Body, "instructions pour une IA") {
		t.Fatalf("notes %+v", n)
	}
}
