// Package webpush sends Web Push notifications (RFC 8030) to the browsers
// that subscribed in the web interface: payload encryption (RFC 8291,
// aes128gcm) and VAPID authentication (RFC 8292). It talks only to the push
// services of the browser vendors (Apple, Google, Mozilla, Microsoft); the
// payload is end-to-end encrypted for the subscribed device.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var b64u = base64.RawURLEncoding

// decodeB64 accepts base64url with or without padding (browsers differ).
func decodeB64(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	if b, err := b64u.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

// Subscription is what PushManager.subscribe() returns in the browser.
type Subscription struct {
	Endpoint string
	P256dh   string // base64url, 65-byte uncompressed P-256 point
	Auth     string // base64url, 16 bytes
}

// pushHosts are the push services a subscription may point to. Anything
// else is refused so the server never posts to an arbitrary URL.
var pushHosts = []string{
	"web.push.apple.com", ".push.apple.com",
	"fcm.googleapis.com",
	"updates.push.services.mozilla.com", ".push.services.mozilla.com",
	".notify.windows.com",
}

// Validate checks a subscription before it is stored.
func (s Subscription) Validate() error {
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(s.Endpoint) > 2048 {
		return errors.New("adresse d'abonnement invalide")
	}
	if u.Port() != "" && u.Port() != "443" {
		return errors.New("adresse d'abonnement invalide")
	}
	host := strings.ToLower(u.Hostname())
	known := false
	for _, h := range pushHosts {
		if host == h || (strings.HasPrefix(h, ".") && strings.HasSuffix(host, h)) {
			known = true
			break
		}
	}
	if !known {
		return fmt.Errorf("service de notification inconnu : %s", host)
	}
	pub, err := decodeB64(s.P256dh)
	if err != nil || len(pub) != 65 {
		return errors.New("clé d'abonnement invalide")
	}
	if _, err := ecdh.P256().NewPublicKey(pub); err != nil {
		return errors.New("clé d'abonnement invalide")
	}
	if a, err := decodeB64(s.Auth); err != nil || len(a) != 16 {
		return errors.New("secret d'abonnement invalide")
	}
	return nil
}

// Keys is the VAPID key pair of this server.
type Keys struct {
	priv *ecdsa.PrivateKey
}

// GenerateKeys returns a new VAPID key pair.
func GenerateKeys() (*Keys, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Keys{priv: k}, nil
}

// ParseKeys reads a private key encoded by Keys.Private.
func ParseKeys(private string) (*Keys, error) {
	raw, err := decodeB64(private)
	if err != nil {
		return nil, errors.New("clé VAPID privée : base64url attendu")
	}
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, fmt.Errorf("clé VAPID privée : %w", err)
	}
	return &Keys{priv: k}, nil
}

// Private returns the private key (32 bytes, base64url). Keep it secret.
func (k *Keys) Private() string {
	b, _ := k.priv.Bytes()
	return b64u.EncodeToString(b)
}

// Public returns the public key (65 bytes, base64url): the
// applicationServerKey the browser subscribes with.
func (k *Keys) Public() string {
	b, _ := k.priv.PublicKey.Bytes()
	return b64u.EncodeToString(b)
}

// vapidHeader returns the Authorization header for endpoint (RFC 8292).
func (k *Keys) vapidHeader(endpoint, subject string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	head := b64u.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, err := json.Marshal(map[string]any{
		"aud": u.Scheme + "://" + u.Host,
		"exp": now.Add(12 * time.Hour).Unix(),
		"sub": subject,
	})
	if err != nil {
		return "", err
	}
	signing := head + "." + b64u.EncodeToString(claims)
	h := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, k.priv, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + b64u.EncodeToString(sig) + ", k=" + k.Public(), nil
}

// recordSize is the aes128gcm record size announced in the header.
const recordSize = 4096

// MaxPayload is the largest plaintext sent: push services accept 4096 bytes
// of encrypted body, header and tag included.
const MaxPayload = 3800

// encrypt encodes plaintext for the subscription (RFC 8291). salt and the
// sender key are parameters so the RFC test vector can be checked.
func encrypt(sub Subscription, plaintext, salt []byte, as *ecdh.PrivateKey) ([]byte, error) {
	uaRaw, err := decodeB64(sub.P256dh)
	if err != nil {
		return nil, err
	}
	ua, err := ecdh.P256().NewPublicKey(uaRaw)
	if err != nil {
		return nil, err
	}
	auth, err := decodeB64(sub.Auth)
	if err != nil {
		return nil, err
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPub := as.PublicKey().Bytes()
	keyInfo := append(append([]byte("WebPush: info\x00"), uaRaw...), asPub...)
	ikm, err := hkdf.Key(sha256.New, shared, auth, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.Write(salt)
	_ = binary.Write(&out, binary.BigEndian, uint32(recordSize))
	out.WriteByte(65) // keyid length: an uncompressed P-256 point
	out.Write(asPub)
	record := append(append([]byte{}, plaintext...), 0x02) // last record, no padding
	return gcm.Seal(out.Bytes(), nonce, record, nil), nil
}

// ErrGone means the subscription no longer exists (the browser
// unsubscribed or the app was removed): delete it.
var ErrGone = errors.New("abonnement expiré")

// Client posts notifications to push services.
type Client struct {
	Keys    *Keys
	Subject string // mailto: or https: contact, required by Apple
	HTTP    *http.Client
	Now     func() time.Time
}

// NewClient returns a client with a bounded HTTP client that never follows
// redirects.
func NewClient(k *Keys, subject string) *Client {
	return &Client{Keys: k, Subject: subject, Now: time.Now, HTTP: &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Options of one notification.
type Options struct {
	TTL     time.Duration // how long the push service keeps it for an offline device
	Urgency string        // very-low | low | normal | high
	Topic   string        // a newer notification with the same topic replaces it
}

// Send encrypts payload and posts it to the subscription's push service.
func (c *Client) Send(ctx context.Context, sub Subscription, payload []byte, o Options) error {
	if err := sub.Validate(); err != nil {
		return err
	}
	if len(payload) > MaxPayload {
		return fmt.Errorf("notification trop longue (%d octets)", len(payload))
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	body, err := encrypt(sub, payload, salt, as)
	if err != nil {
		return err
	}
	auth, err := c.Keys.vapidHeader(sub.Endpoint, c.Subject, c.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	ttl := o.TTL
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	req.Header.Set("TTL", strconv.Itoa(int(ttl/time.Second)))
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", auth)
	if o.Urgency != "" {
		req.Header.Set("Urgency", o.Urgency)
	}
	if o.Topic != "" {
		req.Header.Set("Topic", o.Topic)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return ErrGone
	default:
		return fmt.Errorf("service de notification : HTTP %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
}
