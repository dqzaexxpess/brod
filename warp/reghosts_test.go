package warp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestParseRegHosts(t *testing.T) {
	got, err := ParseRegHosts("API.Example.com, reg2.example.org\nreg3.example.net;reg2.example.org")
	if err != nil || len(got) != 4 || got[0] != "api.example.com" {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := ParseRegHosts(""); err != nil || len(got) != 0 {
		t.Fatalf("пусто: %v %v", got, err)
	}
	for _, bad := range []string{"https://a.example.com", "a.example.com:443", "1.2.3.4", "localhost", "a_b.example.com", "a.example.com/x"} {
		if _, err := ParseRegHosts(bad); err == nil {
			t.Errorf("%q принят", bad)
		}
	}
	if h := RegHosts([]string{"x.example.com", apiHost, "x.example.com"}); len(h) != 2 || h[0] != apiHost || h[1] != "x.example.com" {
		t.Fatalf("список: %v", h)
	}
}

// Первый хост не отвечает — регистрация идёт через следующий; запрос уходит на его имя.
func TestRegisterHostsFallsThrough(t *testing.T) {
	f := &fakeRT{fn: func(r *http.Request) (int, string) {
		if r.URL.Host == apiHost {
			return 0, ""
		}
		if r.Method == http.MethodPost {
			return 200, regOK
		}
		return 200, "{}"
	}}
	a, err := RegisterHosts(context.Background(), &http.Client{Transport: f}, []string{"reg2.example.com"})
	if err != nil || a.ID != "dev-1" {
		t.Fatalf("%v %v", a, err)
	}
	if len(f.reqs) != 3 || f.reqs[0].URL.Host != apiHost || f.reqs[1].URL.Host != "reg2.example.com" || f.reqs[2].URL.String() != "https://reg2.example.com"+apiPath+"/reg/dev-1" {
		t.Fatalf("запросы: %v", f.reqs)
	}
}

// Все хосты отказали: в ошибке итог по каждому, по-русски, без тела ответа.
func TestRegisterHostsAllFailSummary(t *testing.T) {
	f := &fakeRT{fn: func(r *http.Request) (int, string) {
		if r.URL.Host == apiHost {
			return 403, `{"secret":"ТОКЕН-В-ТЕЛЕ"}`
		}
		return 0, ""
	}}
	_, err := RegisterHosts(context.Background(), &http.Client{Transport: f}, []string{"reg2.example.com"})
	if err == nil {
		t.Fatal("ждали ошибку")
	}
	s := err.Error()
	if !strings.Contains(s, apiHost+": регистрация: ответ API: HTTP 403") || !strings.Contains(s, "reg2.example.com: ") || strings.Contains(s, "ТОКЕН") {
		t.Fatalf("итог: %s", s)
	}
}

func TestShortErr(t *testing.T) {
	cases := map[string]error{
		"таймаут":                       context.DeadlineExceeded,
		"прервано":                      context.Canceled,
		"TLS не отвечает":               errors.New(`Post "https://x/y": net/http: TLS handshake timeout`),
		"соединение отклонено":          errors.New("dial tcp 1.2.3.4:443: connect: connection refused"),
		"имя не разрешилось":            errors.New("dial tcp: lookup a.b: no such host"),
		"ответ API: HTTP 429":           errors.New("POST u: HTTP 429: тело"),
		"прокси недоступен или отказал": errors.New("proxyconnect tcp: dial tcp 127.0.0.1:1: x"),
	}
	for want, err := range cases {
		if got := ShortErr(err); !strings.HasPrefix(got, want) {
			t.Errorf("%v → %q, ждали %q", err, got, want)
		}
	}
	if got := ShortErr(errors.New("странность пароль123 тут"), "пароль123"); strings.Contains(got, "пароль123") {
		t.Fatalf("секрет не скрыт: %s", got)
	}
}

func TestProxyClient(t *testing.T) {
	for _, ok := range []string{"socks5://127.0.0.1:1080", "socks5h://u:p@h.example:1", "http://127.0.0.1:8080", "https://p.example:443"} {
		if c, err := ProxyClient(ok, time.Second); err != nil || c == nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "127.0.0.1:1080", "ftp://h:1", "socks5://", "http://:80"} {
		if _, err := ProxyClient(bad, time.Second); err == nil {
			t.Errorf("%q принят", bad)
		}
	}
	if _, err := ProxyClient("ftp://user:секрет-пароль@h:1", time.Second); err == nil || strings.Contains(err.Error(), "секрет-пароль") {
		t.Fatalf("пароль прокси попал в ошибку: %v", err)
	}
}
