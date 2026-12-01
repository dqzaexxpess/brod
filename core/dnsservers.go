package core

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// SetDNSServers — настройка «DNS-серверы через туннель» (dns.servers): список серверов, которыми резолвятся заблокированные и «всё через выход»
// домены (сервер «remote» в DNS движка TUN). Записи через запятую, пробел или перевод строки. Пусто (по умолчанию) — один DoH-сервер 1.1.1.1, как и
// раньше. Один сервер заменяет его. Два и больше опрашиваются параллельно, берётся первый успешный ответ (транспорт движка group, режим parallel).
// Запись: IP или имя (это DoH, порт 443, путь /dns-query), либо адрес со схемой https://, tls://, tcp://, udp:// (порт и путь по желанию).
// Меняется перезапуском ядра (как tun.*). Без режима TUN в конфиге движка DNS-серверов нет, настройка не действует.
const SetDNSServers = "dns.servers"

// maxDNSServers — предел списка: каждый сервер получает копию каждого запроса.
const maxDNSServers = 8

// dnsServerSpec — разобранная запись списка.
type dnsServerSpec struct {
	Type string // https | tls | tcp | udp
	Host string
	Port int    // 0 — по умолчанию типа
	Path string // только https; пусто — /dns-query
}

// key — каноническая запись (для устранения повторов).
func (s dnsServerSpec) key() string {
	return s.Type + "://" + net.JoinHostPort(s.Host, strconv.Itoa(s.Port)) + s.Path
}

// object — описание сервера в конфиге движка (без тега).
func (s dnsServerSpec) object(tag, detour, resolver string) map[string]any {
	o := map[string]any{"type": s.Type, "tag": tag, "server": s.Host, "detour": detour}
	if s.Port != 0 {
		o["server_port"] = s.Port
	}
	if s.Type == "https" && s.Path != "" && s.Path != "/dns-query" {
		o["path"] = s.Path
	}
	if _, err := netip.ParseAddr(s.Host); err != nil { // имя сервера резолвится в «local» (мимо туннеля: туннеля без адреса ещё нет)
		o["domain_resolver"] = resolver
	}
	return o
}

// parseDNSServers разбирает значение настройки. Пустая строка — пустой список без ошибки.
func parseDNSServers(v string) ([]dnsServerSpec, error) {
	fields := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	var out []dnsServerSpec
	seen := map[string]bool{}
	for _, f := range fields {
		s, err := parseDNSServer(f)
		if err != nil {
			return nil, fmt.Errorf("%w: DNS-сервер %q: %v", ErrInvalid, f, err)
		}
		if seen[s.key()] {
			continue
		}
		seen[s.key()] = true
		out = append(out, s)
	}
	if len(out) > maxDNSServers {
		return nil, fmt.Errorf("%w: DNS-серверов не больше %d", ErrInvalid, maxDNSServers)
	}
	return out, nil
}

func parseDNSServer(raw string) (dnsServerSpec, error) {
	s := dnsServerSpec{Type: "https"}
	rest := raw
	if i := strings.Index(raw, "://"); i >= 0 {
		s.Type = strings.ToLower(raw[:i])
		rest = raw[i+3:]
		switch s.Type {
		case "https", "tls", "tcp", "udp":
		default:
			return s, fmt.Errorf("схема %q не поддерживается (https, tls, tcp, udp)", s.Type)
		}
	}
	hostport := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		hostport, s.Path = rest[:i], rest[i:]
		if s.Type != "https" {
			return s, fmt.Errorf("путь допустим только у https")
		}
		if u, err := url.Parse("https://x" + s.Path); err != nil || u.RawQuery != "" || u.Fragment != "" {
			return s, fmt.Errorf("недопустимый путь")
		}
	}
	if hostport == "" || strings.Contains(hostport, "@") {
		return s, fmt.Errorf("нужен адрес сервера")
	}
	host := hostport
	if strings.HasPrefix(hostport, "[") { // [IPv6] или [IPv6]:порт
		end := strings.Index(hostport, "]")
		if end < 0 {
			return s, fmt.Errorf("не закрыта скобка IPv6")
		}
		host = hostport[1:end]
		if tail := hostport[end+1:]; tail != "" {
			if !strings.HasPrefix(tail, ":") {
				return s, fmt.Errorf("после ] ожидается :порт")
			}
			p, err := parseDNSPort(tail[1:])
			if err != nil {
				return s, err
			}
			s.Port = p
		}
		if a, err := netip.ParseAddr(host); err != nil || !a.Is6() {
			return s, fmt.Errorf("в скобках нужен адрес IPv6")
		}
	} else if a, err := netip.ParseAddr(hostport); err == nil { // голый IPv4 или IPv6
		host = a.String()
	} else if i := strings.LastIndex(hostport, ":"); i >= 0 {
		host = hostport[:i]
		p, err := parseDNSPort(hostport[i+1:])
		if err != nil {
			return s, err
		}
		s.Port = p
	}
	if a, err := netip.ParseAddr(host); err == nil {
		host = a.String()
		if a.IsUnspecified() || a.IsMulticast() {
			return s, fmt.Errorf("недопустимый адрес")
		}
	} else if !validDNSHostname(host) {
		return s, fmt.Errorf("недопустимое имя сервера")
	}
	s.Host = host
	return s, nil
}

func parseDNSPort(p string) (int, error) {
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("порт %q: нужно число 1–65535", p)
	}
	return n, nil
}

func validDNSHostname(h string) bool {
	if h == "" || len(h) > 253 || strings.HasSuffix(h, "-") {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(h, "."), ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return false
			}
		}
	}
	return true
}

func dnsServersSetting(v string) error {
	_, err := parseDNSServers(v)
	return err
}

// remoteDNSServers строит сервер(ы) «remote»: заданный список (один сервер — сам по себе, несколько — группа parallel) либо прежний DoH из upstream.
// Теги участников remote-1…remote-N, тег группы — «remote», так что правила DNS и итоговый сервер от списка не зависят.
func remoteDNSServers(specs []dnsServerSpec, upstream string) []any {
	switch len(specs) {
	case 0:
		return []any{map[string]any{"type": "https", "tag": "remote", "server": upstream, "detour": OutActive, "domain_resolver": "local"}}
	case 1:
		return []any{specs[0].object("remote", OutActive, "local")}
	}
	var out []any
	var tags []string
	for i, s := range specs {
		tag := "remote-" + strconv.Itoa(i+1)
		tags = append(tags, tag)
		out = append(out, s.object(tag, OutActive, "local"))
	}
	return append(out, map[string]any{"type": "group", "tag": "remote", "servers": tags, "mode": "parallel"})
}
