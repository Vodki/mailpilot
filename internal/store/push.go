package store

import (
	"context"
	"time"
)

// PushSubscription is a browser that receives Web Push notifications.
type PushSubscription struct {
	ID       int64
	Endpoint string
	P256dh   string
	Auth     string
	Device   string
	Failures int
}

// SavePushSubscription adds a subscription, or refreshes its keys if the
// endpoint is already known.
func (s *Store) SavePushSubscription(ctx context.Context, p PushSubscription) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO push_subscriptions(endpoint, p256dh, auth, device) VALUES(?, ?, ?, ?)
		ON CONFLICT(endpoint) DO UPDATE SET p256dh = excluded.p256dh, auth = excluded.auth, device = excluded.device,
		failures = 0, last_error = ''`, p.Endpoint, p.P256dh, p.Auth, p.Device)
	return err
}

// DeletePushSubscription removes a subscription; deleting an unknown one is
// not an error.
func (s *Store) DeletePushSubscription(ctx context.Context, endpoint string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM push_subscriptions WHERE endpoint = ?", endpoint)
	return err
}

// PushSubscriptions returns every subscription, oldest first.
func (s *Store) PushSubscriptions(ctx context.Context) ([]PushSubscription, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, endpoint, p256dh, auth, device, failures FROM push_subscriptions ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []PushSubscription
	for rows.Next() {
		var p PushSubscription
		if err := rows.Scan(&p.ID, &p.Endpoint, &p.P256dh, &p.Auth, &p.Device, &p.Failures); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// RecordPushResult notes the outcome of a send ("" = delivered).
func (s *Store) RecordPushResult(ctx context.Context, id int64, errText string, now time.Time) error {
	if errText == "" {
		_, err := s.db.ExecContext(ctx, "UPDATE push_subscriptions SET last_ok_at = ?, failures = 0, last_error = '' WHERE id = ?",
			ts(now), id)
		return err
	}
	_, err := s.db.ExecContext(ctx, "UPDATE push_subscriptions SET failures = failures + 1, last_error = ? WHERE id = ?", errText, id)
	return err
}
