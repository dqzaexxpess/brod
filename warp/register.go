package warp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Хосты API регистрации. Встроенный один (api.cloudflareclient.com: другие имена в коде не известны и не выдумываются); список
// расширяется настройкой warp.reg_hosts (имена через запятую) — на случай, когда у Cloudflare или у зеркала появится другое имя.
var regHostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,62}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,62}[A-Za-z0-9])?)+$`)

// ParseRegHosts разбирает значение настройки warp.reg_hosts (имена через запятую, пробел или перевод строки). Принимаются только DNS-имена:
// сертификат проверяется по имени, а у IP-адреса его не проверить. Пустая строка — без дополнительных хостов.
func ParseRegHosts(s string) ([]string, error) {
	var out []string
	for _, h := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' || r == ';' }) {
		h = strings.ToLower(h)
		tld := h[strings.LastIndexByte(h, '.')+1:]
		if !regHostRe.MatchString(h) || strings.Trim(tld, "0123456789") == "" {
			return nil, fmt.Errorf("хост регистрации %q: нужно DNS-имя вида api.example.com (без схемы, пути и порта)", h)
		}
		out = append(out, h)
	}
	return out, nil
}

// RegHosts — встроенный хост и дополнительные (без повторов, встроенный первым).
func RegHosts(extra []string) []string {
	out := []string{apiHost}
	seen := map[string]bool{apiHost: true}
	for _, h := range extra {
		if !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

var httpCodeRe = regexp.MustCompile(`HTTP (\d{3})`)

// stageErr — ShortErr с пометкой этапа («регистрация», «включение WARP»), который проставляет register.
func stageErr(err error) string {
	for _, st := range []string{"регистрация: ", "включение WARP: ", "смена ключа на MASQUE: "} {
		if strings.HasPrefix(err.Error(), st) {
			return st + ShortErr(errors.New(strings.TrimPrefix(err.Error(), st)))
		}
	}
	return ShortErr(err)
}

// ShortErr превращает сетевую ошибку в короткую фразу для человека. Адреса, тело ответа и значения из redact (пароль прокси и т. п.)
// в неё не попадают; неизвестная ошибка обрезается до 120 знаков.
func ShortErr(err error, redact ...string) string {
	if err == nil {
		return ""
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err // без адреса запроса
	}
	msg := err.Error()
	if i := strings.Index(msg, `": `); strings.HasPrefix(msg, `Post "`) && i > 0 {
		msg = msg[i+3:]
	}
	low := strings.ToLower(msg)
	switch {
	case errors.Is(err, context.Canceled):
		return "прервано"
	case strings.Contains(low, "tls handshake timeout"):
		return "TLS не отвечает (похоже на блокировку по SNI)"
	case errors.Is(err, context.DeadlineExceeded), strings.Contains(low, "timeout"), strings.Contains(low, "deadline exceeded"), strings.Contains(low, "i/o timeout"):
		return "таймаут"
	case strings.Contains(low, "connection refused"):
		return "соединение отклонено"
	case strings.Contains(low, "no such host"):
		return "имя не разрешилось"
	case strings.Contains(low, "network is unreachable"), strings.Contains(low, "no route to host"):
		return "сеть недоступна"
	case strings.Contains(low, "connection reset"), strings.Contains(low, "eof"):
		return "соединение сброшено"
	case strings.Contains(low, "certificate"):
		return "сертификат не прошёл проверку"
	case strings.Contains(low, "proxyconnect"), strings.Contains(low, "socks"):
		if m := httpCodeRe.FindStringSubmatch(msg); m != nil {
			return "прокси ответил HTTP " + m[1]
		}
		return "прокси недоступен или отказал"
	}
	if m := httpCodeRe.FindStringSubmatch(msg); m != nil {
		return "ответ API: HTTP " + m[1]
	}
	for _, r := range redact {
		if r != "" {
			msg = strings.ReplaceAll(msg, r, "***")
		}
	}
	if rs := []rune(msg); len(rs) > 120 {
		msg = string(rs[:120]) + "…"
	}
	return msg
}

// RegisterHosts регистрирует устройство, перебирая хосты API (встроенный и extra) по очереди. c == nil — прямое соединение: встроенный
// хост пробуется ещё и без SNI (nosni.go). c != nil — этот клиент (прокси, активный узел), без запасного пути без SNI: адреса apiAddrs
// клиент через прокси не получил бы. Ошибка перечисляет исход по каждому хосту; секретов в ней нет.
func RegisterHosts(ctx context.Context, c *http.Client, extra []string) (*Account, error) {
	return overHosts(ctx, c, extra, apiPath, register)
}

// overHosts выполняет шаг регистрации fn по хостам API по очереди (см. RegisterHosts); общий для WireGuard- и MASQUE-регистрации.
func overHosts[T any](ctx context.Context, c *http.Client, extra []string, path string, fn func(ctx context.Context, c *http.Client, base string) (*T, error)) (*T, error) {
	var why []string
	for _, h := range RegHosts(extra) {
		base := "https://" + h + path
		hc := c
		if hc == nil {
			hc = &http.Client{Timeout: 6 * time.Second}
		}
		a, err := fn(ctx, hc, base)
		if err == nil {
			return a, nil
		}
		why = append(why, h+": "+stageErr(err))
		if ctx.Err() != nil {
			break
		}
		if c == nil && h == apiHost {
			if a2, err2 := fn(ctx, noSNIClient(10*time.Second), base); err2 == nil {
				return a2, nil
			} else {
				why = append(why, h+" без SNI: "+stageErr(err2))
			}
		}
	}
	return nil, errors.New(strings.Join(why, "; "))
}

// ProxyClient строит клиент через прокси из URL (socks5, socks5h, http, https). Ошибка не содержит самого URL (в нём может быть пароль).
func ProxyClient(raw string, timeout time.Duration) (*http.Client, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("прокси: нужен адрес вида socks5://127.0.0.1:1080 или http://127.0.0.1:8080")
	}
	switch strings.ToLower(u.Scheme) {
	case "socks5", "socks5h", "http", "https":
	default:
		return nil, errors.New("прокси: поддерживаются схемы socks5, socks5h, http и https")
	}
	return &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: http.ProxyURL(u), DisableKeepAlives: true}}, nil
}
