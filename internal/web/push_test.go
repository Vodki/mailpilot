package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type fakePusher struct {
	subs   map[string]PushSubscription
	device string
	tests  int
}

func (p *fakePusher) PublicKey() string { return "BPUBLICKEY" }

func (p *fakePusher) Subscribe(_ context.Context, s PushSubscription, device string) error {
	if !strings.HasPrefix(s.Endpoint, "https://web.push.apple.com/") {
		return errors.New("service de notification inconnu")
	}
	p.subs[s.Endpoint], p.device = s, device
	return nil
}

func (p *fakePusher) Unsubscribe(_ context.Context, endpoint string) error {
	delete(p.subs, endpoint)
	return nil
}

func (p *fakePusher) Test(context.Context) (int, error) {
	p.tests++
	return len(p.subs), nil
}

func withPush(f *fixture) *fakePusher {
	f.t.Helper()
	p := &fakePusher{subs: map[string]PushSubscription{}}
	srv, err := New(Deps{Config: f.srv.cfg, Store: f.st, Mailbox: f.mb, Composer: f.comp, Assistant: f.ask, Push: p,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Version: "test", Now: f.srv.now})
	if err != nil {
		f.t.Fatal(err)
	}
	f.srv, f.h = srv, srv.Handler()
	return p
}

func TestPushPanelOnlyWhenEnabled(t *testing.T) {
	f := newFixture(t)
	f.login()
	if body := f.do("GET", "/v/inbox", nil, nil).Body.String(); strings.Contains(body, `id="push"`) {
		t.Fatal("push panel shown without a pusher")
	}
	withPush(f)
	body := f.do("GET", "/v/inbox", nil, nil).Body.String()
	if !strings.Contains(body, `data-key="BPUBLICKEY"`) || !strings.Contains(body, `id="push-toggle"`) {
		t.Fatal("push panel missing")
	}
}

func TestPushSubscribeTestUnsubscribe(t *testing.T) {
	f := newFixture(t)
	f.login()
	p := withPush(f)
	iphone := map[string]string{"Accept": "application/json", "User-Agent": "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1"}
	post := func(fields url.Values) (int, actionResult) {
		t.Helper()
		if fields.Get("csrf") == "" {
			fields.Set("csrf", f.csrf)
		}
		rec := f.do("POST", "/notifications", fields, iphone)
		var res actionResult
		_ = json.Unmarshal(rec.Body.Bytes(), &res)
		return rec.Code, res
	}
	if code, _ := post(url.Values{"csrf": {"faux"}, "op": {"tester"}}); code != http.StatusForbidden {
		t.Fatalf("bad csrf: %d", code)
	}
	if code, res := post(url.Values{"op": {"tester"}}); code != http.StatusConflict || !strings.Contains(res.Message, "Aucun appareil") {
		t.Fatalf("test without device: %d %+v", code, res)
	}
	ep := "https://web.push.apple.com/QGuQ"
	if code, res := post(url.Values{"op": {"abonner"}, "endpoint": {ep}, "p256dh": {"k"}, "auth": {"a"}}); code != http.StatusOK || !res.OK {
		t.Fatalf("subscribe: %d %+v", code, res)
	}
	if p.subs[ep].P256dh != "k" || p.device != "iPhone · Safari" {
		t.Fatalf("stored %+v %q", p.subs, p.device)
	}
	if code, _ := post(url.Values{"op": {"abonner"}, "endpoint": {"https://evil.test/x"}}); code != http.StatusBadRequest {
		t.Fatalf("bad endpoint: %d", code)
	}
	if code, res := post(url.Values{"op": {"tester"}}); code != http.StatusOK || !strings.Contains(res.Message, "1 appareil") {
		t.Fatalf("test: %d %+v", code, res)
	}
	if code, _ := post(url.Values{"op": {"desabonner"}, "endpoint": {ep}}); code != http.StatusOK || len(p.subs) != 0 {
		t.Fatalf("unsubscribe: %d %v", code, p.subs)
	}
	// Cross-site posts are refused before anything else.
	rec := f.do("POST", "/notifications", url.Values{"csrf": {f.csrf}, "op": {"tester"}}, map[string]string{"Sec-Fetch-Site": "cross-site"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site: %d", rec.Code)
	}
}

func TestPushOffWithoutPusher(t *testing.T) {
	f := newFixture(t)
	f.login()
	rec := f.do("POST", "/notifications", url.Values{"csrf": {f.csrf}, "op": {"tester"}}, map[string]string{"Accept": "application/json"})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d", rec.Code)
	}
}
