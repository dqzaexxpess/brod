package warp

import (
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// ParseConf разбирает конфиг wg-quick (WARP от wgcf, wireguard-go, другого генератора) в аккаунт: PrivateKey, Address, первый [Peer]
// (PublicKey, Endpoint) и необязательный Reserved («1, 2, 3»). Параметры AmneziaWG из [Interface] (Jc, Jmin, Jmax, S1–S4, H1–H4, I1–I5; имена
// без учёта регистра) сохраняются в Account.AWG и заменяют генерируемую маску. Остальное (DNS, PostUp, AllowedIPs) не берётся: чужой конфиг
// ничего не исполняет. Значения ключей в тексте ошибок не показываются.
func ParseConf(text string) (*Account, error) {
	text = strings.TrimPrefix(text, "\xef\xbb\xbf")
	iface, peer := map[string]string{}, map[string]string{}
	section, seenPeer := "", false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' && line[len(line)-1] == ']' {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			if section == "peer" {
				if seenPeer {
					section = "" // только первый [Peer]
				}
				seenPeer = true
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		switch section {
		case "interface":
			iface[k] = v
		case "peer":
			peer[k] = v
		}
	}
	priv, pubPeer, ep := iface["privatekey"], peer["publickey"], peer["endpoint"]
	if priv == "" || pubPeer == "" || iface["address"] == "" {
		return nil, errors.New("в конфиге не хватает PrivateKey, Address или PublicKey пира (формат wg-quick: секции [Interface] и [Peer])")
	}
	pk, err := decodeKey32(priv)
	if err != nil {
		return nil, errors.New("PrivateKey: не ключ WireGuard (ожидается base64 из 32 байт)")
	}
	if _, err := decodeKey32(pubPeer); err != nil {
		return nil, errors.New("PublicKey пира: не ключ WireGuard (ожидается base64 из 32 байт)")
	}
	ecPriv, err := ecdh.X25519().NewPrivateKey(pk)
	if err != nil {
		return nil, errors.New("PrivateKey: не ключ WireGuard")
	}
	acc := &Account{
		PrivateKey: priv, PublicKey: base64.StdEncoding.EncodeToString(ecPriv.PublicKey().Bytes()), PeerPublicKey: pubPeer,
		EndpointHost: ep, CreatedAt: time.Now().UTC(),
	}
	for _, a := range strings.Split(iface["address"], ",") {
		a = strings.TrimSpace(a)
		if i := strings.IndexByte(a, '/'); i >= 0 {
			a = a[:i]
		}
		ip, err := netip.ParseAddr(a)
		if err != nil {
			return nil, errors.New("Address: не IP-адрес")
		}
		if ip.Is4() && acc.AddrV4 == "" {
			acc.AddrV4 = ip.String()
		} else if ip.Is6() && acc.AddrV6 == "" {
			acc.AddrV6 = ip.String()
		}
	}
	awg, err := awgFromSection(iface)
	if err != nil {
		return nil, fmt.Errorf("AmneziaWG: %w", err)
	}
	acc.AWG = awg
	if acc.AddrV4 == "" {
		return nil, errors.New("Address: нужен IPv4-адрес интерфейса (например 172.16.0.2/32)")
	}
	if r := iface["reserved"]; r != "" {
		var b []byte
		for _, f := range strings.FieldsFunc(r, func(r rune) bool { return r == ',' || r == ' ' }) {
			n, err := strconv.Atoi(f)
			if err != nil || n < 0 || n > 255 {
				return nil, fmt.Errorf("Reserved: ожидаются три числа 0–255")
			}
			b = append(b, byte(n))
		}
		if len(b) != 3 {
			return nil, errors.New("Reserved: ожидаются три числа 0–255")
		}
		acc.ClientID = base64.StdEncoding.EncodeToString(b)
	}
	return acc, nil
}

func decodeKey32(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != 32 {
		return nil, errors.New("key")
	}
	return b, nil
}
