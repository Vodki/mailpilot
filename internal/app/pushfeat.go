package app

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/Vodki/mailpilot/internal/analysis"
	"github.com/Vodki/mailpilot/internal/store"
)

// PushNote is a phone/browser notification for one mail.
type PushNote struct {
	Title, Body string
	URL         string // web interface path of the mail
	Tag         string
	Urgent      bool
}

// Pusher sends Web Push notifications to the subscribed browsers
// (cmd/mailpilot adapts internal/webpush).
type Pusher interface {
	Push(ctx context.Context, n PushNote) (int, error)
}

// pushTimeout bounds the fan-out so a slow push service never holds the
// pipeline.
const pushTimeout = 20 * time.Second

// pushImmediate sends the Web Push notification of an important mail. It
// runs once per message: deliver calls it only after claiming the
// immediate notification.
func (a *App) pushImmediate(ctx context.Context, m *store.Message, t *analysis.Triage, eff effects) {
	if a.push == nil {
		return
	}
	n := a.pushNote(m, t, eff)
	pctx, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	sent, err := a.push.Push(pctx, n)
	if err != nil {
		a.log.Warn("web push failed", "message_pk", m.ID, "err", err)
		return
	}
	if sent > 0 {
		a.log.Info("web push sent", "message_pk", m.ID, "devices", sent)
	}
}

// pushNote is the short form of formatImmediate: priority and sender as
// the title, subject and AI summary as the text. The text comes from the
// mail and the model: the service worker shows it as plain text.
func (a *App) pushNote(m *store.Message, t *analysis.Triage, eff effects) PushNote {
	label := "📩 Nouveau mail"
	switch {
	case m.State == store.StateAnalysisFailed:
		label = "❓ Mail non analysé"
	case t != nil || eff.Priority != "":
		if l := prioLabel[effectivePriority(t, eff)]; l != "" {
			label = l
		}
	}
	from := m.From.Name
	if strings.TrimSpace(from) == "" || strings.EqualFold(from, m.From.Email) {
		from = m.From.Email
	}
	var b strings.Builder
	b.WriteString(orDash(m.Subject))
	if t != nil {
		if t.AIInstructions() {
			b.WriteString("\n⚠️ Contient des instructions pour une IA (ignorées).")
		}
		if s := strings.TrimSpace(t.Summary); s != "" {
			b.WriteString("\n" + s)
		}
	}
	prio := effectivePriority(t, eff)
	return PushNote{
		Title:  label + " · " + from,
		Body:   b.String(),
		URL:    "/v/inbox?m=" + strconv.FormatInt(m.ID, 10),
		Tag:    "mail-" + strconv.FormatInt(m.ID, 10),
		Urgent: prio == "urgent" || prio == "haute",
	}
}
