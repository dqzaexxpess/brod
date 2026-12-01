package warp

// MASQUE как второй транспорт WARP (CONNECT-IP, RFC 9484 в варианте Cloudflare). Схема регистрации по устройству клиента usque:
//  1. POST /reg с обычным ключом X25519 (как у WireGuard-регистрации): создаётся устройство, приходит id и token;
//  2. PATCH /reg/{id} с открытым ключом ECDSA P-256 (PKIX DER, base64), key_type "secp256r1" и tunnel_type "masque": ответ содержит
//     config.peers[0] (открытый ключ эндпоинта и его адреса) и config.interface.addresses (адреса клиента).
//
// Схема сверена 2026-11-30 с исходниками usque и warp-reg-gw (путь /v0a4471, CF-Client-Version a-6.35-4471, UA «WARP for Android»;
// ответ без обёртки result, порт v4/v6 «:0»). Живую регистрацию с этого компьютера ещё не делали (нет проверки у владельца): имена полей ответа разбираются терпимо (PEM или base64 DER,
// адрес с портом и без), но живую проверку должен сделать владелец. Для MASQUE всегда создаётся отдельное устройство: у уже
// настроенного WireGuard-аккаунта ключ не меняется, пока не выяснено, обратима ли смена режима.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// MasqueDefaultPort — порт HTTP/3 (и h2) эндпоинта MASQUE.
const MasqueDefaultPort = 443

// MasqueAccount — MASQUE-устройство в аккаунте. Содержит секреты (приватный ключ, токен).
type MasqueAccount struct {
	ID            string    `json:"id"`
	Token         string    `json:"token"`
	PrivateKey    string    `json:"private_key"`     // ECDSA P-256, base64 от DER (x509.MarshalECPrivateKey)
	PublicKey     string    `json:"public_key"`      // свой открытый ключ, base64 от PKIX DER (его получил Cloudflare)
	PeerPublicKey string    `json:"peer_public_key"` // открытый ключ эндпоинта, base64 от PKIX DER (закрепление)
	AddrV4        string    `json:"addr_v4"`
	AddrV6        string    `json:"addr_v6,omitempty"`
	Host          string    `json:"host"` // адрес эндпоинта (IP или имя, без порта)
	Port          uint16    `json:"port,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// HasWireGuard: в аккаунте есть данные обычного WARP (WireGuard/AWG).
func (a *Account) HasWireGuard() bool {
	return a != nil && a.PrivateKey != "" && a.PeerPublicKey != ""
}

// HasMasque: в аккаунте есть всё нужное для outbound'а masque.
func (a *Account) HasMasque() bool {
	m := a.masque()
	return m != nil && m.PrivateKey != "" && m.PeerPublicKey != "" && m.Host != "" && (m.AddrV4 != "" || m.AddrV6 != "")
}

func (a *Account) masque() *MasqueAccount {
	if a == nil {
		return nil
	}
	return a.Masque
}

// Validate проверяет форму данных MASQUE: ключи разбираются как P-256 и лежат в формате, который ждёт движок.
func (m *MasqueAccount) Validate() error {
	if m == nil {
		return errors.New("нет данных MASQUE")
	}
	if m.Host == "" || (m.AddrV4 == "" && m.AddrV6 == "") {
		return errors.New("не хватает адреса эндпоинта или адресов клиента")
	}
	if _, err := parseECPriv(m.PrivateKey); err != nil {
		return fmt.Errorf("private_key: %w", err)
	}
	if _, err := normalizeECPub(m.PeerPublicKey); err != nil {
		return fmt.Errorf("peer_public_key: %w", err)
	}
	return nil
}

func parseECPriv(b64 string) (*ecdsa.PrivateKey, error) {
	der, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, errors.New("не base64")
	}
	k, err := x509.ParseECPrivateKey(der)
	if err != nil {
		return nil, errors.New("не ключ ECDSA (ожидается base64 от DER)")
	}
	if k.Curve != elliptic.P256() {
		return nil, errors.New("нужна кривая P-256")
	}
	return k, nil
}

// normalizeECPub приводит открытый ключ ECDSA P-256 из PEM или base64 DER (PKIX) к base64 DER.
func normalizeECPub(s string) (string, error) {
	s = strings.TrimSpace(s)
	var der []byte
	if blk, _ := pem.Decode([]byte(s)); blk != nil {
		der = blk.Bytes
	} else {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return "", errors.New("не PEM и не base64")
		}
		der = b
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return "", errors.New("не открытый ключ PKIX")
	}
	ec, ok := pub.(*ecdsa.PublicKey)
	if !ok || ec.Curve != elliptic.P256() {
		return "", errors.New("нужен открытый ключ ECDSA P-256")
	}
	return base64.StdEncoding.EncodeToString(der), nil
}

// GenerateECKey создаёт пару ECDSA P-256: приватный (base64 DER SEC1, формат опции private_key движка) и открытый (base64 PKIX DER).
func GenerateECKey() (priv, pub string, err error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	pd, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return "", "", err
	}
	qd, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(pd), base64.StdEncoding.EncodeToString(qd), nil
}

// splitHostPort отделяет необязательный порт: «162.159.198.2:443», «[2606::1]:443», «host», «2606::1».
func splitHostPort(s string) (host string, port uint16) {
	s = strings.TrimSpace(s)
	if h, p, err := net.SplitHostPort(s); err == nil {
		n, _ := strconv.Atoi(p)
		return h, uint16(n)
	}
	return strings.Trim(s, "[]"), 0
}

// registerMasque — два шага схемы usque против base. Ошибки несут пометку этапа («регистрация: », «смена ключа на MASQUE: »).
func registerMasque(ctx context.Context, c *http.Client, base string) (*MasqueAccount, error) {
	_, wgPub, err := GenerateKey() // обычный ключ нужен только для первого запроса; приватную часть не храним
	if err != nil {
		return nil, err
	}
	data, err := doAs(ctx, c, masqueUserAgent, masqueClientVersion, http.MethodPost, base+"/reg", "", map[string]any{
		"key": wgPub, "install_id": "", "fcm_token": "", "model": "PC", "serial_number": "", "locale": "en_US", "key_type": "curve25519", "tunnel_type": "wireguard",
		"tos": time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
	})
	if err != nil {
		return nil, fmt.Errorf("регистрация: %w", err)
	}
	var r struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &r); err != nil || r.ID == "" || r.Token == "" {
		return nil, fmt.Errorf("регистрация: неожиданный ответ (id=%q)", r.ID)
	}
	priv, pub, err := GenerateECKey()
	if err != nil {
		return nil, err
	}
	data, err = doAs(ctx, c, masqueUserAgent, masqueClientVersion, http.MethodPatch, base+"/reg/"+r.ID, r.Token, map[string]any{
		"key": pub, "key_type": "secp256r1", "tunnel_type": "masque",
	})
	if err != nil {
		return nil, fmt.Errorf("смена ключа на MASQUE: %w", err)
	}
	var e struct {
		Config struct {
			Peers []struct {
				PublicKey string `json:"public_key"`
				Endpoint  struct {
					Host string `json:"host"`
					V4   string `json:"v4"`
					V6   string `json:"v6"`
				} `json:"endpoint"`
			} `json:"peers"`
			Interface struct {
				Addresses struct {
					V4 string `json:"v4"`
					V6 string `json:"v6"`
				} `json:"addresses"`
			} `json:"interface"`
		} `json:"config"`
	}
	if err := json.Unmarshal(data, &e); err != nil || len(e.Config.Peers) == 0 {
		return nil, errors.New("смена ключа на MASQUE: в ответе нет peers (схема API могла измениться)")
	}
	p := e.Config.Peers[0]
	peerPub, err := normalizeECPub(p.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("смена ключа на MASQUE: ключ эндпоинта: %v (ответ не как у MASQUE: режим не включился?)", err)
	}
	// IPv4-адрес эндпоинта предпочтительнее имени: не нужен DNS (на части сетей он подменён)
	var host string
	var port uint16
	for _, s := range []string{p.Endpoint.V4, p.Endpoint.Host, p.Endpoint.V6} {
		if h, pt := splitHostPort(s); h != "" {
			host, port = h, pt
			break
		}
	}
	if host == "" {
		return nil, errors.New("смена ключа на MASQUE: в ответе нет адреса эндпоинта")
	}
	// порт WireGuard (2408 и т. п.) к MASQUE не относится; «0» в v4/v6 Cloudflare означает «порт не задан»
	if port == 0 || port == 2408 {
		port = MasqueDefaultPort
	}
	ad := e.Config.Interface.Addresses
	if ad.V4 == "" && ad.V6 == "" {
		return nil, errors.New("смена ключа на MASQUE: в ответе нет адресов клиента")
	}
	return &MasqueAccount{
		ID: r.ID, Token: r.Token, PrivateKey: priv, PublicKey: pub, PeerPublicKey: peerPub,
		AddrV4: ad.V4, AddrV6: ad.V6, Host: host, Port: port, CreatedAt: time.Now().UTC(),
	}, nil
}

// RegisterMasqueHosts регистрирует MASQUE-устройство, перебирая хосты API так же, как RegisterHosts (c == nil: прямое соединение,
// у встроенного хоста ещё и запасной путь без SNI). Ошибка перечисляет исход по каждому хосту; секретов в ней нет.
func RegisterMasqueHosts(ctx context.Context, c *http.Client, extra []string) (*MasqueAccount, error) {
	return overHosts(ctx, c, extra, masqueAPIPath, registerMasque)
}

// MasqueOptions — параметры генерируемого outbound'а masque.
type MasqueOptions struct {
	Tag      string // по умолчанию "warp": так на WARP ссылаются detour цепочек, как и у wireguard-endpoint'а
	Host     string // подмена адреса эндпоинта (по умолчанию из аккаунта)
	Port     uint16 // подмена порта (по умолчанию из аккаунта, иначе 443)
	MTU      uint32 // по умолчанию 1280
	VHTTP    string // auto | h3 | h2 (по умолчанию auto: h3 с откатом на h2)
	SNI      string // по умолчанию движок шлёт www.cloudflare.com (прямое имя эндпоинта режется)
	IPv4Only bool   // без IPv6-адреса клиента
}

// MasqueOutbound строит JSON-объект outbound'а type=masque (профиль cloudflare) sing-box-lx. Nil, если MASQUE-данных нет.
func (a *Account) MasqueOutbound(o MasqueOptions) map[string]any {
	if !a.HasMasque() {
		return nil
	}
	m := a.Masque
	if o.Tag == "" {
		o.Tag = "warp"
	}
	host := firstNonEmpty(o.Host, m.Host)
	port := o.Port
	if port == 0 {
		port = m.Port
	}
	if port == 0 {
		port = MasqueDefaultPort
	}
	if o.MTU == 0 {
		o.MTU = 1280
	}
	out := map[string]any{
		"type": "masque", "tag": o.Tag, "server": host, "server_port": port, "profile": "cloudflare",
		"vhttp": firstNonEmpty(o.VHTTP, "auto"), "private_key": m.PrivateKey, "public_key": m.PeerPublicKey, "mtu": o.MTU,
	}
	if m.AddrV4 != "" {
		out["ip"] = m.AddrV4
	}
	if m.AddrV6 != "" && (!o.IPv4Only || m.AddrV4 == "") {
		out["ipv6"] = m.AddrV6
	}
	if o.SNI != "" {
		out["tls"] = map[string]any{"enabled": true, "server_name": o.SNI}
	}
	return out
}
