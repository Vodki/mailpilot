package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Vodki/mailpilot/internal/store"
)

// PushSubscription is a browser's PushManager subscription.
type PushSubscription struct {
	Endpoint, P256dh, Auth string
}

// Pusher keeps the Web Push subscriptions (cmd/mailpilot adapts
// internal/webpush). nil: notifications are off.
type Pusher interface {
	PublicKey() string
	Subscribe(ctx context.Context, sub PushSubscription, device string) error
	Unsubscribe(ctx context.Context, endpoint string) error
	Test(ctx context.Context) (int, error)
}

// pushAction subscribes this browser, unsubscribes it, or sends a test
// notification to every subscribed browser.
func (s *Server) pushAction(w http.ResponseWriter, r *http.Request, ws *store.WebSession) {
	if !s.checkCSRF(r, ws) {
		http.Error(w, "jeton CSRF invalide", http.StatusForbidden)
		return
	}
	if s.push == nil {
		s.actionReply(w, r, http.StatusServiceUnavailable, actionResult{Message: "Notifications désactivées (web.push.enabled)."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	endpoint := r.PostFormValue("endpoint")
	switch r.PostFormValue("op") {
	case "abonner":
		sub := PushSubscription{Endpoint: endpoint, P256dh: r.PostFormValue("p256dh"), Auth: r.PostFormValue("auth")}
		if err := s.push.Subscribe(ctx, sub, deviceLabel(r.UserAgent())); err != nil {
			s.actionReply(w, r, http.StatusBadRequest, actionResult{Message: "Notifications : " + err.Error()})
			return
		}
		_ = s.st.Audit(ctx, "web", "push_subscribe", deviceLabel(r.UserAgent()))
		s.actionReply(w, r, http.StatusOK, actionResult{OK: true, Message: "Notifications activées sur cet appareil"})
	case "desabonner":
		if err := s.push.Unsubscribe(ctx, endpoint); err != nil {
			s.fail(w, "push unsubscribe", err)
			return
		}
		_ = s.st.Audit(ctx, "web", "push_unsubscribe", deviceLabel(r.UserAgent()))
		s.actionReply(w, r, http.StatusOK, actionResult{OK: true, Message: "Notifications coupées sur cet appareil"})
	case "tester":
		n, err := s.push.Test(ctx)
		switch {
		case err != nil:
			s.actionReply(w, r, http.StatusBadGateway, actionResult{Message: "Notification de test refusée : " + err.Error()})
		case n == 0:
			s.actionReply(w, r, http.StatusConflict, actionResult{Message: "Aucun appareil abonné."})
		default:
			s.actionReply(w, r, http.StatusOK, actionResult{OK: true, Message: "Notification de test envoyée (" + strconv.Itoa(n) + " appareil" + plural(n) + ")"})
		}
	default:
		http.Error(w, "opération inconnue", http.StatusBadRequest)
	}
}

// deviceLabel names a device in the list and the logs, without keeping the
// whole User-Agent.
func deviceLabel(ua string) string {
	os := "appareil"
	switch {
	case strings.Contains(ua, "iPhone"):
		os = "iPhone"
	case strings.Contains(ua, "iPad"):
		os = "iPad"
	case strings.Contains(ua, "Android"):
		os = "Android"
	case strings.Contains(ua, "Mac OS X"):
		os = "Mac"
	case strings.Contains(ua, "Windows"):
		os = "Windows"
	case strings.Contains(ua, "Linux"):
		os = "Linux"
	}
	br := ""
	switch {
	case strings.Contains(ua, "Edg/"):
		br = "Edge"
	case strings.Contains(ua, "Firefox/"):
		br = "Firefox"
	case strings.Contains(ua, "Chrome/"):
		br = "Chrome"
	case strings.Contains(ua, "Safari/"):
		br = "Safari"
	}
	if br == "" {
		return os
	}
	return os + " · " + br
}

func plural(n int) string {
	if n > 1 {
		return "s"
	}
	return ""
}
