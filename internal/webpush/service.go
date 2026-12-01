package webpush

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Vodki/mailpilot/internal/config"
	"github.com/Vodki/mailpilot/internal/store"
)

// settingPrivateKey holds the generated VAPID private key in the database
// when MAILPILOT_VAPID_PRIVATE_KEY is not set.
const settingPrivateKey = "vapid_private_key"

// Notification is what the service worker shows.
type Notification struct {
	Title   string `json:"title"`
	Body    string `json:"body"`
	URL     string `json:"url"`           // same-origin path opened on tap
	Tag     string `json:"tag,omitempty"` // a notification with the same tag replaces the previous one
	Urgency string `json:"-"`             // high for important mail
}

// Service keeps the subscriptions and sends notifications to all of them.
type Service struct {
	st     *store.Store
	client *Client
	log    *slog.Logger
	now    func() time.Time
	mu     sync.Mutex // one fan-out at a time: keeps failure counts consistent
}

// NewService loads the VAPID key (environment, then database), or creates
// and stores one on first start so nobody has to handle it.
func NewService(ctx context.Context, cfg *config.Config, st *store.Store, log *slog.Logger) (*Service, error) {
	var keys *Keys
	var err error
	switch {
	case !cfg.Web.Push.PrivateKey.Empty():
		keys, err = ParseKeys(cfg.Web.Push.PrivateKey.Reveal())
		if err != nil {
			return nil, fmt.Errorf("%s: %w", config.EnvVAPIDPrivateKey, err)
		}
	default:
		saved, err := st.GetSetting(ctx, settingPrivateKey)
		if err != nil {
			return nil, err
		}
		if saved != "" {
			if keys, err = ParseKeys(saved); err != nil {
				return nil, err
			}
		} else {
			if keys, err = GenerateKeys(); err != nil {
				return nil, err
			}
			if err := st.SetSetting(ctx, settingPrivateKey, keys.Private()); err != nil {
				return nil, err
			}
			log.Info("web push: VAPID key created and stored in the database")
		}
	}
	return &Service{st: st, client: NewClient(keys, Subject(cfg)), log: log.With("component", "webpush"), now: time.Now}, nil
}

// Subject is the contact the push services see in the VAPID token (Apple
// requires one): web.push.subject, else the public HTTPS address, else the
// mailbox address.
func Subject(cfg *config.Config) string {
	if s := cfg.Web.Push.Subject; s != "" {
		return s
	}
	if u, err := url.Parse(cfg.Web.PublicURL); err == nil && u.Scheme == "https" && u.Host != "" {
		return "https://" + u.Host
	}
	if strings.Contains(cfg.IMAP.Username, "@") {
		return "mailto:" + cfg.IMAP.Username
	}
	return "mailto:mailpilot@localhost"
}

// PublicKey is the applicationServerKey for PushManager.subscribe().
func (s *Service) PublicKey() string { return s.client.Keys.Public() }

// Subscribe stores (or refreshes) a browser subscription.
func (s *Service) Subscribe(ctx context.Context, sub Subscription, device string) error {
	if err := sub.Validate(); err != nil {
		return err
	}
	return s.st.SavePushSubscription(ctx, store.PushSubscription{Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth, Device: device})
}

// Unsubscribe forgets a subscription.
func (s *Service) Unsubscribe(ctx context.Context, endpoint string) error {
	return s.st.DeletePushSubscription(ctx, endpoint)
}

// Count returns the number of subscribed browsers.
func (s *Service) Count(ctx context.Context) int {
	subs, err := s.st.PushSubscriptions(ctx)
	if err != nil {
		return 0
	}
	return len(subs)
}

// maxFailures drops a subscription that keeps failing (a stale device).
const maxFailures = 20

// Notify sends n to every subscription and returns how many accepted it.
// Gone subscriptions are deleted. It fails only if none accepted it.
func (s *Service) Notify(ctx context.Context, n Notification) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	subs, err := s.st.PushSubscriptions(ctx)
	if err != nil || len(subs) == 0 {
		return 0, err
	}
	payload, err := encode(n)
	if err != nil {
		return 0, err
	}
	opt := Options{TTL: 24 * time.Hour, Urgency: n.Urgency, Topic: topic(n.Tag)}
	sent := 0
	var lastErr error
	for _, p := range subs {
		err := s.client.Send(ctx, Subscription{Endpoint: p.Endpoint, P256dh: p.P256dh, Auth: p.Auth}, payload, opt)
		switch {
		case err == nil:
			sent++
			_ = s.st.RecordPushResult(ctx, p.ID, "", s.now())
		case errors.Is(err, ErrGone) || p.Failures+1 >= maxFailures:
			_ = s.st.DeletePushSubscription(ctx, p.Endpoint)
			s.log.Info("push subscription removed", "id", p.ID, "device", p.Device, "reason", err.Error())
		default:
			lastErr = err
			_ = s.st.RecordPushResult(ctx, p.ID, truncate(err.Error(), 300), s.now())
			s.log.Warn("push failed", "id", p.ID, "device", p.Device, "err", err)
		}
	}
	if sent == 0 && lastErr != nil {
		return 0, lastErr
	}
	return sent, nil
}

// encode serializes n, shortening the body so the payload fits.
func encode(n Notification) ([]byte, error) {
	n.Title = truncate(n.Title, 120)
	n.Body = truncate(n.Body, 600)
	for {
		b, err := json.Marshal(n)
		if err != nil || len(b) <= MaxPayload || n.Body == "" {
			return b, err
		}
		n.Body = truncate(n.Body, utf8.RuneCountInString(n.Body)/2)
	}
}

// topic turns a tag into a Topic header (base64url alphabet, 32 chars max).
func topic(tag string) string {
	var b strings.Builder
	for _, r := range tag {
		if b.Len() == 32 {
			break
		}
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	if n <= 1 {
		return string(r[:n])
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
