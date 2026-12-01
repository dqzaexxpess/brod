package core

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type rt func(*http.Request) (*http.Response, error)

func (f rt) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func traceClient(body string, fail bool) *http.Client {
	return &http.Client{Transport: rt(func(*http.Request) (*http.Response, error) {
		if fail {
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}
}

func TestDiagnosticsFindings(t *testing.T) {
	c := startCore(t, t.TempDir())
	find := func(r DiagResult, level string) bool {
		for _, f := range r.Findings {
			if f.Level == level {
				return true
			}
		}
		return false
	}
	c.diagEnv = diagEnv{
		http4:  traceClient("ip=203.0.113.9\nloc=nl\ncolo=AMS\nwarp=off\n", false),
		http6:  traceClient("", true),
		txt:    func(context.Context, string) ([]string, error) { return []string{"172.68.1.1"}, nil },
		traceV: "https://x/trace", trace6: "https://x/trace6",
	}
	r := c.Diagnostics(context.Background())
	if r.IP != "203.0.113.9" || r.Country != "NL" || r.Colo != "AMS" || r.IPv6 != "" || r.Resolver != "172.68.1.1" || r.VPNOn {
		t.Fatalf("%+v", r)
	}
	if !find(r, "info") || !find(r, "ok") { // VPN выключен (info) и публичный резолвер Cloudflare (ok)
		t.Fatalf("выводы: %+v", r.Findings)
	}
	// интернета нет
	c.diagEnv.http4 = traceClient("", true)
	c.diagEnv.adapts = func() []netAdapter { return nil } // ни одного подключения
	c.diagEnv.procs = func() []string { return []string{"Hiddify.exe"} }
	c.diagEnv.tcp = func(context.Context, string) bool { return false }
	r = c.Diagnostics(context.Background())
	if r.IP != "" || !find(r, "bad") {
		t.Fatalf("без IPv4 должен быть вывод bad: %+v", r)
	}
	hasTitle := func(title string) bool {
		for _, f := range r.Findings {
			if f.Title == title {
				return true
			}
		}
		return false
	}
	if !hasTitle("Сети нет совсем") || !hasTitle("Найден другой VPN") {
		t.Fatalf("нет вывода о полном отсутствии сети или о чужом VPN: %+v", r.Findings)
	}
	// часть публичных адресов отвечает: выборочная блокировка
	c.diagEnv.tcp = func(_ context.Context, a string) bool { return a == "1.1.1.1:443" }
	if r = c.Diagnostics(context.Background()); !hasTitle("Выборочная блокировка") {
		t.Fatalf("%+v", r.Findings)
	}
}

func TestResolverKind(t *testing.T) {
	for ip, want := range map[string]string{"1.1.1.1": "Cloudflare", "172.68.5.5": "Cloudflare", "8.8.8.8": "Google", "74.125.1.1": "Google", "9.9.9.9": "Quad9", "37.140.1.1": "", "2a00:1450:4001::1": "Google"} {
		if got := resolverKind(ip); got != want {
			t.Errorf("%s: %q, ждали %q", ip, got, want)
		}
	}
}

func TestDiagnosticsUnderOtherVPN(t *testing.T) {
	c := startCore(t, t.TempDir())
	c.diagEnv = diagEnv{
		http4:  traceClient("ip=203.0.113.9\nloc=se\ncolo=ARN\nwarp=off\n", false),
		http6:  traceClient("", true),
		txt:    func(context.Context, string) ([]string, error) { return nil, io.ErrUnexpectedEOF },
		traceV: "https://x/trace", trace6: "https://x/trace6",
		geo: geoURLs{}, // базы не опрашиваются: адреса не заданы
		adapts: func() []netAdapter {
			return []netAdapter{
				{Name: "Ethernet", Desc: "Realtek", Up: true, Metric: 35, Gateways: ips("192.168.1.1"), DefRoute: true, RouteCost: 35},
				{Name: "throne-tun", Desc: "sing-tun Tunnel", Up: true, Virtual: true, Metric: 1, DefRoute: true, RouteCost: 1},
			}
		},
		procs: func() []string { return []string{"Throne.exe"} },
	}
	has := func(r DiagResult, title, sub string) bool {
		for _, f := range r.Findings {
			if f.Title == title && strings.Contains(f.Detail, sub) {
				return true
			}
		}
		return false
	}
	r := c.Diagnostics(context.Background())
	if r.VPNOn {
		t.Skip("VPN включён в тестовом ядре")
	}
	if !has(r, "Brod выключен, но найден другой VPN", "не ваш обычный адрес") {
		t.Fatalf("при чужом VPN нельзя говорить «ваш обычный адрес»: %+v", r.Findings)
	}
	for _, f := range r.Findings {
		if strings.Contains(f.Detail, "ваш обычный адрес 203") {
			t.Fatalf("ложная формулировка: %+v", f)
		}
	}
	// Radmin без лучшего маршрута: info, а не warn
	c.diagEnv.adapts = func() []netAdapter {
		return []netAdapter{
			{Name: "Ethernet", Desc: "Realtek", Up: true, Metric: 35, Gateways: ips("192.168.1.1"), DefRoute: true, RouteCost: 35},
			{Name: "Radmin VPN", Desc: "Famatech Radmin VPN Ethernet Adapter", Up: true, Metric: 1, Gateways: ips("26.0.0.1"), DefRoute: true, RouteCost: 9257},
		}
	}
	c.diagEnv.procs = func() []string { return []string{"RvControlSvc.exe"} }
	r = c.Diagnostics(context.Background())
	for _, f := range r.Findings {
		if f.Level == "warn" && strings.Contains(f.Title, "другой VPN") {
			t.Fatalf("Radmin не должен быть warn: %+v", f)
		}
	}
	if !has(r, "Найден виртуальный адаптер другой программы", "Radmin VPN") || !has(r, "VPN выключен", "обычный адрес") {
		t.Fatalf("%+v", r.Findings)
	}
}
