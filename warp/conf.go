package warp

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"strings"
)

// ConfOptions — параметры профиля wg-quick (AmneziaWG) для переноса WARP в другой клиент (Throne, AmneziaVPN, WireGuard с поддержкой AWG).
type ConfOptions struct {
	Endpoint string // host или IP; по умолчанию 162.159.192.1 для масок и engage.cloudflareclient.com для обычного WireGuard
	Port     uint16 // по умолчанию 4500 для масок и 2408 для обычного WireGuard
	MTU      uint32 // по умолчанию 1280
	// Mask: none (обычный WireGuard), dns (I1 = DNS-запрос A), stun (I1 = STUN Binding Request), quic (I1 = QUIC Initial с ClientHello
	// браузера) и sip (I1 = SIP INVITE). Пакеты quic и sip строит движок (патч 0012), в файле они фиксированные: один пакет на все рукопожатия.
	Mask           string
	MaskDomain     string // имя в DNS-запросе и SNI quic; по умолчанию yandex.ru (dns) и www.google.com (quic), для sip необязательно
	Browser        string // chrome | firefox | curl, только quic; по умолчанию chrome
	Jc, Jmin, Jmax uint32
	IPv4Only       bool
	Keepalive      uint16 // по умолчанию 25
}

// ErrConf — параметры экспорта не подходят.
type ErrConf struct{ Why string }

func (e *ErrConf) Error() string { return e.Why }

// WGQuick собирает профиль wg-quick. Параметры AmneziaWG: Jc, Jmin, Jmax, S1 = S2 = 0 и H1–H4 = 1–4 (стандартные типы пакетов WireGuard: сервер
// WARP заголовки не понимает), I1 под выбранную маску. Приватный ключ внутри: файл нужно отдавать только владельцу аккаунта.
func (a *Account) WGQuick(o ConfOptions) (string, error) {
	if a == nil || a.PrivateKey == "" || a.PeerPublicKey == "" || a.AddrV4 == "" {
		return "", &ErrConf{"аккаунт WARP не настроен"}
	}
	mask := strings.ToLower(strings.TrimSpace(o.Mask))
	if mask == "" {
		mask = "none"
	}
	own := a.HasAWG()
	if own { // свой профиль AmneziaWG заменяет маску целиком: параметры пишутся как в аккаунте
		mask = "own"
	}
	var i1 string
	switch mask {
	case "none", "own":
	case "dns":
		d := firstNonEmpty(strings.TrimSpace(o.MaskDomain), "yandex.ru")
		pkt, err := dnsQueryPacket(d)
		if err != nil {
			return "", err
		}
		i1 = pkt
	case "stun":
		pkt, err := stunBindingPacket()
		if err != nil {
			return "", err
		}
		i1 = pkt
	case "quic", "sip":
		d, br := strings.TrimSpace(o.MaskDomain), ""
		if mask == "quic" {
			d, br = firstNonEmpty(d, "www.google.com"), firstNonEmpty(strings.TrimSpace(o.Browser), "chrome")
		}
		pkt, err := engineI1(mask, d, br)
		if err != nil {
			return "", err
		}
		i1 = pkt
	default:
		return "", &ErrConf{"неизвестная маска: " + o.Mask}
	}
	host := strings.TrimSpace(o.Endpoint)
	port := o.Port
	if own {
		ch, cp := a.ConfEndpoint()
		host, port = firstNonEmpty(host, ch, "engage.cloudflareclient.com"), pick16(port, pick16(cp, 2408))
	} else if mask == "none" {
		host = firstNonEmpty(host, "engage.cloudflareclient.com")
		if port == 0 {
			port = 2408
		}
	} else {
		host = firstNonEmpty(host, "162.159.192.1")
		if port == 0 {
			port = 4500
		}
	}
	if strings.ContainsAny(host, " \t\r\n[]") || strings.Contains(host, "=") {
		return "", &ErrConf{"адрес сервера содержит недопустимые символы"}
	}
	if strings.Contains(host, ":") { // IPv6 в квадратные скобки
		host = "[" + host + "]"
	}
	mtu := o.MTU
	if mtu == 0 {
		mtu = 1280
	}
	if mtu < 576 || mtu > 1500 {
		return "", &ErrConf{"MTU вне диапазона 576–1500"}
	}
	ka := o.Keepalive
	if ka == 0 {
		ka = 25
	}
	addrs := a.AddrV4 + "/32"
	allowed := "0.0.0.0/0, ::/0"
	dns := "1.1.1.1, 1.0.0.1"
	if o.IPv4Only || a.AddrV6 == "" {
		allowed = "0.0.0.0/0"
	} else {
		addrs += ", " + a.AddrV6 + "/128"
		dns += ", 2606:4700:4700::1111, 2606:4700:4700::1001"
	}
	var b strings.Builder
	b.WriteString("[Interface]\n")
	fmt.Fprintf(&b, "PrivateKey = %s\nAddress = %s\nDNS = %s\nMTU = %d\n", a.PrivateKey, addrs, dns, mtu)
	if own {
		for _, k := range AWGKeys {
			if v, ok := a.AWG[k]; ok && v != "" {
				fmt.Fprintf(&b, "%s = %s\n", awgLabel[k], v)
			}
		}
	} else if mask != "none" {
		fmt.Fprintf(&b, "Jc = %d\nJmin = %d\nJmax = %d\nS1 = 0\nS2 = 0\nH1 = 1\nH2 = 2\nH3 = 3\nH4 = 4\n", pick(o.Jc, 4), pick(o.Jmin, 40), pick(o.Jmax, 70))
		if i1 != "" {
			fmt.Fprintf(&b, "I1 = %s\n", i1)
		}
	}
	fmt.Fprintf(&b, "\n[Peer]\nPublicKey = %s\nAllowedIPs = %s\nEndpoint = %s:%d\nPersistentKeepalive = %d\n", a.PeerPublicKey, allowed, host, port, ka)
	return b.String(), nil
}

// dnsQueryPacket — DNS-запрос A для domain, как значение I1 (`<b 0x…>`).
func dnsQueryPacket(domain string) (string, error) {
	d := strings.TrimSuffix(strings.TrimSpace(domain), ".")
	if d == "" || len(d) > 253 {
		return "", &ErrConf{"домен маскировки пуст или длиннее 253 байт"}
	}
	var q []byte
	id := make([]byte, 2)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	q = append(q, id...)
	q = append(q, 0x01, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0) // RD, QDCOUNT = 1
	for _, label := range strings.Split(d, ".") {
		if label == "" || len(label) > 63 {
			return "", &ErrConf{"в домене маскировки пустая или слишком длинная часть"}
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return "", &ErrConf{"в домене маскировки допустимы только буквы, цифры, «-» и «_»"}
			}
		}
		q = append(q, byte(len(label)))
		q = append(q, label...)
	}
	q = append(q, 0, 0, 1, 0, 1) // корень, QTYPE A, QCLASS IN
	return hexCPS(q), nil
}

// stunBindingPacket — STUN Binding Request (RFC 5389): 20 байт, случайный идентификатор транзакции.
func stunBindingPacket() (string, error) {
	p := make([]byte, 20)
	binary.BigEndian.PutUint16(p[0:], 0x0001)
	binary.BigEndian.PutUint16(p[2:], 0)
	binary.BigEndian.PutUint32(p[4:], 0x2112A442)
	if _, err := rand.Read(p[8:]); err != nil {
		return "", err
	}
	return hexCPS(p), nil
}

func pick16(v, d uint16) uint16 {
	if v == 0 {
		return d
	}
	return v
}

func hexCPS(b []byte) string {
	const digits = "0123456789abcdef"
	var s strings.Builder
	s.WriteString("<b 0x")
	for _, c := range b {
		s.WriteByte(digits[c>>4])
		s.WriteByte(digits[c&15])
	}
	s.WriteString(">")
	return s.String()
}
