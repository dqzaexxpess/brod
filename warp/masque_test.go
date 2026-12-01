package warp

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// peerPEM возвращает фиктивный открытый ключ «эндпоинта» P-256 в виде PEM и его base64 DER.
func peerKeys(t *testing.T) (pemStr, b64 string) {
	t.Helper()
	_, pub, err := GenerateECKey()
	if err != nil {
		t.Fatal(err)
	}
	der, _ := base64.StdEncoding.DecodeString(pub)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), pub
}

type masqueSrv struct {
	mu     sync.Mutex
	paths  []string
	bodies []map[string]any
	auth   []string
}

func newMasqueSrv(t *testing.T, peer string, patchCode int, patchBody func(peer string) string) (*httptest.Server, *masqueSrv) {
	t.Helper()
	ms := &masqueSrv{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		ms.mu.Lock()
		ms.paths = append(ms.paths, r.Method+" "+r.URL.Path)
		ms.bodies = append(ms.bodies, m)
		ms.auth = append(ms.auth, r.Header.Get("Authorization"))
		ms.mu.Unlock()
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"id":"dev-m","token":"tok-m","config":{"peers":[]}}`))
			return
		}
		w.WriteHeader(patchCode)
		_, _ = w.Write([]byte(patchBody(peer)))
	}))
	t.Cleanup(srv.Close)
	return srv, ms
}

func okPatch(peer string) string {
	b, _ := json.Marshal(map[string]any{"config": map[string]any{
		"peers":     []any{map[string]any{"public_key": peer, "endpoint": map[string]any{"host": "engage.cloudflareclient.com:2408", "v4": "162.159.198.2:0", "v6": "[2606:4700:103::2]:0"}}},
		"interface": map[string]any{"addresses": map[string]any{"v4": "172.16.0.2", "v6": "2606:4700:110:8000::2"}},
	}})
	return string(b)
}

func TestRegisterMasqueFlow(t *testing.T) {
	pemPeer, b64Peer := peerKeys(t)
	for name, peer := range map[string]string{"pem": pemPeer, "der": b64Peer} {
		t.Run(name, func(t *testing.T) {
			srv, ms := newMasqueSrv(t, peer, 200, okPatch)
			m, err := registerMasque(context.Background(), srv.Client(), srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			if len(ms.paths) != 2 || ms.paths[0] != "POST /reg" || ms.paths[1] != "PATCH /reg/dev-m" || ms.auth[0] != "" || ms.auth[1] != "Bearer tok-m" {
				t.Fatalf("запросы: %v %v", ms.paths, ms.auth)
			}
			if ms.bodies[1]["key_type"] != "secp256r1" || ms.bodies[1]["tunnel_type"] != "masque" || ms.bodies[1]["key"] != m.PublicKey {
				t.Fatalf("тело смены ключа: %v", ms.bodies[1])
			}
			if m.PeerPublicKey != b64Peer || m.Host != "162.159.198.2" || m.Port != 443 || m.AddrV4 != "172.16.0.2" || m.AddrV6 == "" || m.ID != "dev-m" {
				t.Fatalf("аккаунт: %+v", m)
			}
			if err := m.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRegisterMasqueErrors(t *testing.T) {
	_, b64Peer := peerKeys(t)
	cases := map[string]struct {
		code int
		body func(string) string
		want string
	}{
		"http":    {403, func(string) string { return "denied-secret-body" }, "смена ключа на MASQUE: "},
		"nopeers": {200, func(string) string { return `{"config":{"peers":[]}}` }, "в ответе нет peers"},
		"wgkey":   {200, func(string) string { return okPatch("AAAA") }, "ключ эндпоинта"},
		"noaddrs": {200, func(p string) string {
			return strings.Replace(okPatch(p), `"v4":"172.16.0.2","v6":"2606:4700:110:8000::2"`, `"v4":""`, 1)
		}, "нет адресов клиента"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv, _ := newMasqueSrv(t, b64Peer, c.code, c.body)
			_, err := registerMasque(context.Background(), srv.Client(), srv.URL)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("ошибка %v, ждали %q", err, c.want)
			}
		})
	}
	// итог по хостам: этап сохраняется, тело ответа в человеческий итог не попадает
	if got := stageErr(errors2("смена ключа на MASQUE: PATCH x: HTTP 403: denied-secret-body")); got != "смена ключа на MASQUE: ответ API: HTTP 403" {
		t.Fatalf("stageErr: %q", got)
	}
}

type errString string

func (e errString) Error() string { return string(e) }
func errors2(s string) error      { return errString(s) }

func TestMasqueOutboundShape(t *testing.T) {
	_, b64Peer := peerKeys(t)
	priv, pub, _ := GenerateECKey()
	a := &Account{Masque: &MasqueAccount{PrivateKey: priv, PublicKey: pub, PeerPublicKey: b64Peer, AddrV4: "172.16.0.2", AddrV6: "fd01::2", Host: "162.159.198.2"}}
	o := a.MasqueOutbound(MasqueOptions{})
	if o["type"] != "masque" || o["tag"] != "warp" || o["server"] != "162.159.198.2" || o["server_port"] != uint16(443) || o["profile"] != "cloudflare" || o["vhttp"] != "auto" || o["ip"] != "172.16.0.2" || o["ipv6"] != "fd01::2" || o["mtu"] != uint32(1280) {
		t.Fatalf("outbound: %v", o)
	}
	if _, ok := o["tls"]; ok {
		t.Fatal("SNI по умолчанию не задаётся: его выбирает движок")
	}
	if o := a.MasqueOutbound(MasqueOptions{IPv4Only: true, SNI: "example.org", VHTTP: "h2", Port: 8443}); o["ipv6"] != nil || o["server_port"] != uint16(8443) || o["vhttp"] != "h2" || o["tls"].(map[string]any)["server_name"] != "example.org" {
		t.Fatalf("опции: %v", o)
	}
	if (&Account{}).MasqueOutbound(MasqueOptions{}) != nil {
		t.Fatal("без данных MASQUE outbound'а нет")
	}
	if _, err := x509.ParseECPrivateKey(mustB64(t, priv)); err != nil {
		t.Fatal(err)
	}
}

func mustB64(t *testing.T, s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Старый файл аккаунта (без masque) читается как раньше и при записи не обзаводится полем; новый круг JSON сохраняет блок.
func TestAccountJSONCompat(t *testing.T) {
	old := `{"id":"a","token":"t","private_key":"k","public_key":"p","peer_public_key":"pp","addr_v4":"172.16.0.2","addr_v6":"","client_id":"AQID","endpoint_host":"h","created_at":"2026-01-01T00:00:00Z"}`
	var a Account
	if err := json.Unmarshal([]byte(old), &a); err != nil || !a.HasWireGuard() || a.HasMasque() || a.Masque != nil {
		t.Fatalf("старый формат: %v %+v", err, a)
	}
	b, _ := json.Marshal(a)
	if strings.Contains(string(b), "masque") {
		t.Fatalf("пустой блок masque не должен писаться: %s", b)
	}
	a.Masque = &MasqueAccount{ID: "m", PrivateKey: "x"}
	b, _ = json.Marshal(a)
	var back Account
	if err := json.Unmarshal(b, &back); err != nil || back.Masque == nil || back.Masque.ID != "m" || back.PrivateKey != "k" {
		t.Fatalf("круг: %v %+v", err, back)
	}
}
