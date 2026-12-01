package main

import (
	"context"

	"github.com/Vodki/mailpilot/internal/app"
	"github.com/Vodki/mailpilot/internal/web"
	"github.com/Vodki/mailpilot/internal/webpush"
)

// appPusher adapts webpush.Service to the app's notification hook.
type appPusher struct{ s *webpush.Service }

func (p appPusher) Push(ctx context.Context, n app.PushNote) (int, error) {
	urgency := "normal"
	if n.Urgent {
		urgency = "high"
	}
	return p.s.Notify(ctx, webpush.Notification{Title: n.Title, Body: n.Body, URL: n.URL, Tag: n.Tag, Urgency: urgency})
}

// webPusher adapts webpush.Service to the web interface, so the web package
// never imports webpush (archtest).
type webPusher struct{ s *webpush.Service }

func (p webPusher) PublicKey() string { return p.s.PublicKey() }

func (p webPusher) Subscribe(ctx context.Context, sub web.PushSubscription, device string) error {
	return p.s.Subscribe(ctx, webpush.Subscription{Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth}, device)
}

func (p webPusher) Unsubscribe(ctx context.Context, endpoint string) error {
	return p.s.Unsubscribe(ctx, endpoint)
}

func (p webPusher) Test(ctx context.Context) (int, error) {
	return p.s.Notify(ctx, webpush.Notification{
		Title: "🔔 mailpilot",
		Body:  "Les notifications fonctionnent : tu seras prévenu à chaque mail important.",
		URL:   "/v/urgent", Tag: "test", Urgency: "normal",
	})
}
