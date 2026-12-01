package webpush

import (
	"context"
	"crypto/ecdh"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Vodki/mailpilot/internal/config"
	"github.com/Vodki/mailpilot/internal/store"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return st
}

func testConfig() *config.Config {
	cfg := config.Default()
	cfg.IMAP.Username = "louis@example.test"
	return &cfg
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestServiceKeepsItsKey(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	cfg := testConfig()
	a, err := NewService(ctx, cfg, st, quiet())
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewService(ctx, cfg, st, quiet())
	if err != nil {
		t.Fatal(err)
	}
	if a.PublicKey() != b.PublicKey() {
		t.Fatal("key changed across restarts")
	}
	k, _ := GenerateKeys()
	cfg.Web.Push.PrivateKey = config.NewSecret(k.Private())
	c, err := NewService(ctx, cfg, st, quiet())
	if err != nil || c.PublicKey() != k.Public() {
		t.Fatal("environment key not used")
	}
	cfg.Web.Push.PrivateKey = config.NewSecret("abc")
	if _, err := NewService(ctx, cfg, st, quiet()); err == nil {
		t.Fatal("bad environment key accepted")
	}
}

func TestSubject(t *testing.T) {
	cfg := testConfig()
	if s := Subject(cfg); s != "mailto:louis@example.test" {
		t.Fatal(s)
	}
	cfg.Web.PublicURL = "https://mail.example.test/x"
	if s := Subject(cfg); s != "https://mail.example.test" {
		t.Fatal(s)
	}
	cfg.Web.Push.Subject = "mailto:moi@example.test"
	if s := Subject(cfg); s != "mailto:moi@example.test" {
		t.Fatal(s)
	}
}

func TestNotifyDropsGoneSubscriptions(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	svc, err := NewService(ctx, testConfig(), st, quiet())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		switch {
		case strings.HasPrefix(r.URL.Path, "/gone"):
			w.WriteHeader(http.StatusGone)
		case strings.HasPrefix(r.URL.Path, "/flaky"):
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusCreated)
		}
	}))
	defer srv.Close()
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.TLSClientConfig.InsecureSkipVerify = true //nolint:gosec // test server
	tr.DialContext = (&netDialer{addr: srv.Listener.Addr().String()}).dial
	svc.client.HTTP.Transport = tr

	sub := func(path string) Subscription {
		ua, _ := ecdh.P256().GenerateKey(nil)
		return Subscription{Endpoint: "https://web.push.apple.com" + path, P256dh: b64u.EncodeToString(ua.PublicKey().Bytes()), Auth: b64u.EncodeToString(make([]byte, 16))}
	}
	for _, p := range []string{"/ok", "/gone", "/flaky"} {
		if err := svc.Subscribe(ctx, sub(p), "iPhone"); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.Subscribe(ctx, Subscription{Endpoint: "https://evil.test/x"}, ""); err == nil {
		t.Fatal("unknown push service accepted")
	}
	n, err := svc.Notify(ctx, Notification{Title: "Urgent", Body: strings.Repeat("é", 5000), URL: "/v/inbox?m=1", Tag: "mail-1", Urgency: "high"})
	if err != nil || n != 1 {
		t.Fatalf("sent %d, err %v", n, err)
	}
	subs, _ := st.PushSubscriptions(ctx)
	if len(subs) != 2 || subs[1].Failures != 1 {
		t.Fatalf("subscriptions after send: %+v", subs)
	}
	if svc.Count(ctx) != 2 {
		t.Fatal("count")
	}
	_ = svc.Unsubscribe(ctx, "https://web.push.apple.com/flaky")
	_ = svc.Unsubscribe(ctx, "https://web.push.apple.com/ok")
	if n, err := svc.Notify(ctx, Notification{Title: "x"}); n != 0 || err != nil {
		t.Fatalf("no subscription: %d %v", n, err)
	}
}

func TestEncodeFits(t *testing.T) {
	b, err := encode(Notification{Title: strings.Repeat("T", 500), Body: strings.Repeat("😀", 3000), URL: "/v/inbox"})
	if err != nil || len(b) > MaxPayload {
		t.Fatalf("%d bytes, %v", len(b), err)
	}
	if topic("mail-123/é") != "mail-123" {
		t.Fatal(topic("mail-123/é"))
	}
}
