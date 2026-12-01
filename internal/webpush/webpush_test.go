package webpush

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := decodeB64(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// RFC 8291, appendix A.
func TestEncryptRFC8291Vector(t *testing.T) {
	as, err := ecdh.P256().NewPrivateKey(mustB64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	sub := Subscription{
		Endpoint: "https://push.example.net/push/JzLQ3raZJfFBR0aqvOMsLrt54w4rJUsV",
		P256dh:   "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4",
		Auth:     "BTBZMqHH6r4Tts7J_aSIgg",
	}
	got, err := encrypt(sub, []byte("When I grow up, I want to be a watermelon"), mustB64(t, "DGv6ra1nlYgDCS1FRnbzlw"), as)
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64u.EncodeToString(got) != want {
		t.Fatalf("encrypted body mismatch:\n got %s\nwant %s", b64u.EncodeToString(got), want)
	}
}

func TestKeysRoundTrip(t *testing.T) {
	k, err := GenerateKeys()
	if err != nil {
		t.Fatal(err)
	}
	k2, err := ParseKeys(k.Private())
	if err != nil {
		t.Fatal(err)
	}
	if k2.Public() != k.Public() || len(mustB64(t, k.Public())) != 65 {
		t.Fatal("public key not restored")
	}
	if _, err := ParseKeys("pas-une-cle"); err == nil {
		t.Fatal("bad key accepted")
	}
}

func TestValidate(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(nil)
	pub := b64u.EncodeToString(ua.PublicKey().Bytes())
	auth := b64u.EncodeToString(make([]byte, 16))
	ok := []string{"https://web.push.apple.com/QH8x", "https://fcm.googleapis.com/fcm/send/abc", "https://updates.push.services.mozilla.com/wpush/v2/x", "https://wns2-par02p.notify.windows.com/w/?token=x"}
	for _, e := range ok {
		if err := (Subscription{Endpoint: e, P256dh: pub, Auth: auth}).Validate(); err != nil {
			t.Errorf("%s: %v", e, err)
		}
	}
	bad := []Subscription{
		{Endpoint: "http://web.push.apple.com/x", P256dh: pub, Auth: auth},
		{Endpoint: "https://evil.test/x", P256dh: pub, Auth: auth},
		{Endpoint: "https://apple.com.evil.test/x", P256dh: pub, Auth: auth},
		{Endpoint: "https://web.push.apple.com:8443/x", P256dh: pub, Auth: auth},
		{Endpoint: "https://web.push.apple.com/x", P256dh: "AAAA", Auth: auth},
		{Endpoint: "https://web.push.apple.com/x", P256dh: pub, Auth: "AAAA"},
	}
	for _, s := range bad {
		if err := s.Validate(); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}

// decrypt plays the browser: it proves a payload sent by Send can be read
// with the subscription's private key.
func decrypt(t *testing.T, ua *ecdh.PrivateKey, auth, body []byte) []byte {
	t.Helper()
	salt, idlen := body[:16], int(body[20])
	asPub := body[21 : 21+idlen]
	as, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := ua.ECDH(as)
	info := append(append([]byte("WebPush: info\x00"), ua.PublicKey().Bytes()...), asPub...)
	ikm, _ := hkdf.Key(sha256.New, shared, auth, string(info), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	blk, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(blk)
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if plain[len(plain)-1] != 0x02 {
		t.Fatal("missing last-record delimiter")
	}
	return plain[:len(plain)-1]
}

func TestSendToPushService(t *testing.T) {
	keys, _ := GenerateKeys()
	ua, _ := ecdh.P256().GenerateKey(nil)
	auth := []byte("0123456789abcdef")
	var gotBody []byte
	var gotHdr http.Header
	status := http.StatusCreated
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHdr = r.Header.Clone()
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
	}))
	defer srv.Close()
	c := NewClient(keys, "mailto:louis@example.test")
	// Send the allowed Apple host to the test server.
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.TLSClientConfig.InsecureSkipVerify = true //nolint:gosec // test server
	tr.DialContext = (&netDialer{addr: srv.Listener.Addr().String()}).dial
	c.HTTP.Transport = tr
	c.Now = func() time.Time { return time.Unix(1_800_000_000, 0) }

	sub := Subscription{Endpoint: "https://web.push.apple.com/QGuQyavXutnMH", P256dh: b64u.EncodeToString(ua.PublicKey().Bytes()), Auth: b64u.EncodeToString(auth)}
	if err := c.Send(context.Background(), sub, []byte(`{"title":"Bonjour"}`), Options{Urgency: "high", TTL: time.Hour}); err != nil {
		t.Fatal(err)
	}
	if string(decrypt(t, ua, auth, gotBody)) != `{"title":"Bonjour"}` {
		t.Fatal("payload not readable by the subscriber")
	}
	if gotHdr.Get("TTL") != "3600" || gotHdr.Get("Urgency") != "high" || gotHdr.Get("Content-Encoding") != "aes128gcm" {
		t.Fatalf("headers: %v", gotHdr)
	}
	checkVAPID(t, gotHdr.Get("Authorization"), keys)

	status = http.StatusGone
	if err := c.Send(context.Background(), sub, []byte("x"), Options{}); !errors.Is(err, ErrGone) {
		t.Fatalf("410 should be ErrGone, got %v", err)
	}
	status = http.StatusForbidden
	if err := c.Send(context.Background(), sub, []byte("x"), Options{}); err == nil || errors.Is(err, ErrGone) {
		t.Fatalf("403: %v", err)
	}
	if err := c.Send(context.Background(), sub, make([]byte, MaxPayload+1), Options{}); err == nil {
		t.Fatal("oversized payload accepted")
	}
}

func checkVAPID(t *testing.T, h string, keys *Keys) {
	t.Helper()
	if !strings.HasPrefix(h, "vapid t=") || !strings.HasSuffix(h, ", k="+keys.Public()) {
		t.Fatalf("authorization: %q", h)
	}
	jwt := strings.TrimSuffix(strings.TrimPrefix(h, "vapid t="), ", k="+keys.Public())
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt: %q", jwt)
	}
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	_ = json.Unmarshal(mustB64(t, parts[1]), &claims)
	if claims.Aud != "https://web.push.apple.com" || claims.Sub != "mailto:louis@example.test" || claims.Exp != 1_800_000_000+12*3600 {
		t.Fatalf("claims: %+v", claims)
	}
	sig := mustB64(t, parts[2])
	pub, _ := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), mustB64(t, keys.Public()))
	hsh := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, hsh[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("bad VAPID signature")
	}
}
