package core

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
)

func ips(s ...string) []net.IP {
	var out []net.IP
	for _, x := range s {
		out = append(out, net.ParseIP(x))
	}
	return out
}

func TestPickSystemDNS(t *testing.T) {
	ads := []netAdapter{
		{Name: "Loopback", Up: true, Loopback: true, DNS: ips("127.0.0.1")},
		{Name: "Brod", Up: true, DNS: ips("10.77.77.1"), Gateways: ips("10.77.77.2")},
		{Name: "Teredo", Up: true, Tunnel: true, DNS: ips("9.9.9.9")},
		{Name: "Ethernet 2", Up: false, DNS: ips("4.4.4.4"), Gateways: ips("192.168.5.1")},
		{Name: "VirtualBox", Up: true, Metric: 25, DNS: ips("192.168.56.100")},
		{Name: "Wi-Fi", Up: true, Metric: 35, Gateways: ips("192.168.1.1"), DNS: ips("fec0:0:0:ffff::1", "fe80::1", "2001:4860:4860::8888", "192.168.1.1")},
	}
	// у Wi-Fi есть шлюз: он важнее VirtualBox с меньшей метрикой; site-local, link-local и IPv6 пропускаются в пользу IPv4
	if got := pickSystemDNS(ads, "Brod", "10.77.77.1/30"); got != "192.168.1.1" {
		t.Fatalf("ждали 192.168.1.1, получили %q", got)
	}
	// собственный TUN не годится ни по имени, ни по подсети
	only := []netAdapter{{Name: "Other", Up: true, Gateways: ips("1.1.1.2"), DNS: ips("10.77.77.1")}}
	if got := pickSystemDNS(only, "Brod", "10.77.77.1/30"); got != "" {
		t.Fatalf("DNS собственного TUN принят за системный: %q", got)
	}
	// только IPv6: берётся глобальный
	v6 := []netAdapter{{Name: "Wi-Fi", Up: true, Gateways: ips("192.168.1.1"), DNS: ips("fec0:0:0:ffff::1", "2001:4860:4860::8888")}}
	if got := pickSystemDNS(v6, "Brod", ""); got != "2001:4860:4860::8888" {
		t.Fatalf("v6: %q", got)
	}
	if got := pickSystemDNS(nil, "Brod", ""); got != "" {
		t.Fatalf("пусто: %q", got)
	}
}

func TestGatewaysOf(t *testing.T) {
	ads := []netAdapter{
		{Name: "Brod", Up: true, Gateways: ips("10.77.77.2")},
		{Name: "Wi-Fi", Up: true, Gateways: ips("192.168.1.1", "fe80::1", "192.168.1.1")},
		{Name: "Down", Up: false, Gateways: ips("10.0.0.1")},
	}
	g := gatewaysOf(ads, "Brod")
	if len(g) != 1 || g[0].String() != "192.168.1.1" {
		t.Fatalf("%v", g)
	}
}

func TestDetectOtherVPN(t *testing.T) {
	procs := []string{"System", "chrome.exe", "Hiddify.exe", "Throne.exe", "RvControlSvc.exe", "openvpn.exe", "brodd.exe", "Brod.exe"}
	ads := []netAdapter{
		{Name: "Brod", Desc: "Wintun Userspace Tunnel", Up: true},
		{Name: "Radmin VPN", Desc: "Famatech Radmin VPN Ethernet Adapter", Up: true},
		{Name: "Мой туннель", Desc: "WireGuard Tunnel", Up: true},
		{Name: "Ethernet", Desc: "Realtek PCIe GbE", Up: true},
		{Name: "Ghost", Desc: "TAP-Windows Adapter V9", Up: false},
		{Name: "Loopback", Desc: "Software Loopback Interface 1", Loopback: true, Up: true},
		{Name: "Чужой", Desc: "Wintun Userspace Tunnel", Up: true},
	}
	got := strings.Join(detectOtherVPN(procs, ads, "Brod"), " | ")
	for _, want := range []string{"Hiddify (процесс hiddify.exe)", "Throne / NekoRay (процесс throne.exe)", "Radmin VPN (процесс rvcontrolsvc.exe, адаптер)", "OpenVPN (процесс openvpn.exe)", "WireGuard (адаптер)", "неопознанный виртуальный адаптер (Wintun Userspace Tunnel)"} {
		if !strings.Contains(got, want) {
			t.Errorf("нет %q в %q", want, got)
		}
	}
	for _, bad := range []string{"brod", "Brod", "chrome", "Мой туннель", "Чужой", "Realtek", "TAP-Windows"} {
		if strings.Contains(got, bad) {
			t.Errorf("лишнее %q в %q", bad, got)
		}
	}
	// отключённый адаптер и свой TUN не считаются
	if r := detectOtherVPN([]string{"brodd.exe"}, []netAdapter{{Name: "Brod", Desc: "Wintun Userspace Tunnel", Up: true}}, "Brod"); len(r) != 0 {
		t.Fatalf("свой TUN принят за чужой: %v", r)
	}
	if otherVPNNote(nil) != "" || !strings.Contains(otherVPNNote([]string{"Hiddify (адаптер)"}), "недостоверны") {
		t.Fatal("otherVPNNote")
	}
}

func TestClassifyReach(t *testing.T) {
	cases := []struct {
		gw        string
		ok, total int
		class     string
		has       string
	}{
		{gwNone, 0, 7, reachNone, "Сети нет совсем"},
		{gwSilent, 0, 7, reachNone, "не отвечают ни локальный шлюз"},
		{gwAlive, 0, 7, reachUplink, "Роутер отвечает"},
		{gwUnknown, 0, 3, reachNone, "Нет прямого TCP"},
		{gwAlive, 5, 7, reachPartial, "Выборочная блокировка"},
		{gwSilent, 1, 7, reachPartial, "(1 из 7)"},
		{gwAlive, 7, 7, reachOK, ""},
		{gwAlive, 0, 0, "", ""},
	}
	for _, c := range cases {
		class, text := classifyReach(c.gw, c.ok, c.total, []string{"https api.telegram.org"})
		if class != c.class || !strings.Contains(text, c.has) {
			t.Errorf("%+v: %q %q", c, class, text)
		}
	}
	if _, text := classifyReach(gwAlive, 5, 7, []string{"https api.telegram.org"}); !strings.Contains(text, "api.telegram.org") {
		t.Fatal("в выборочной блокировке нужны названия недоступного")
	}
}

func TestProbeGateways(t *testing.T) {
	if got := probeGateways(context.Background(), nil); got != gwNone {
		t.Fatalf("%q", got)
	}
	// живой шлюз: открытый TCP-порт на loopback (53/80/443 заняты быть могут, поэтому проверяем через isRefused отдельно)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	ln.Close()
	_, err = net.Dial("tcp", ln.Addr().String())
	if err == nil || !isRefused(err) {
		t.Fatalf("отказ в соединении не распознан: %v", err)
	}
}

func TestReportReachFindings(t *testing.T) {
	mk := func(gw string, okTests ...string) *Report {
		r := &Report{Warp: ReportWarp{Enabled: true, ProbeOK: true}, Net: ReportNet{Gateway: gw}}
		ok := map[string]bool{}
		for _, t := range okTests {
			ok[t] = true
		}
		for _, n := range []string{"tcp 1.1.1.1:443", "tcp 8.8.8.8:443", "tcp 9.9.9.9:443", "https api.telegram.org", "https cloudflare.com"} {
			r.Conn = append(r.Conn, ReportConn{Test: n, OK: ok[n]})
		}
		r.Conn = append(r.Conn, ReportConn{Test: "tcp ipv6 cloudflare"}) // IPv6 не влияет
		return r
	}
	if f := reportFindings(mk(gwNone)); !reportHas(f, "Сети нет совсем") {
		t.Fatalf("%v", f)
	}
	if f := reportFindings(mk(gwAlive)); !reportHas(f, "Роутер отвечает") {
		t.Fatalf("%v", f)
	}
	r := mk(gwAlive, "tcp 1.1.1.1:443", "tcp 8.8.8.8:443", "tcp 9.9.9.9:443", "https cloudflare.com")
	if f := reportFindings(r); !reportHas(f, "Выборочная блокировка") || !reportHas(f, "api.telegram.org") || r.Net.Reach != reachPartial {
		t.Fatalf("%v %s", f, r.Net.Reach)
	}
	r = mk(gwAlive, "tcp 1.1.1.1:443", "tcp 8.8.8.8:443", "tcp 9.9.9.9:443", "https api.telegram.org", "https cloudflare.com")
	if f := reportFindings(r); reportHas(f, "блокировка") || reportHas(f, "нет совсем") || r.Net.Reach != reachOK {
		t.Fatalf("%v", f)
	}
	r = mk(gwAlive, "tcp 1.1.1.1:443")
	r.OtherVPN = []string{"Hiddify (адаптер)"}
	f := reportFindings(r)
	if !reportHas(f, "недостоверны") || !reportHas(f, "Hiddify") {
		t.Fatalf("%v", f)
	}
}

func TestPhysicalAdaptersSkipsVPNAdapters(t *testing.T) {
	// как в отчёте приёмки Windows: у Radmin шлюз и метрика интерфейса 1, у Ethernet 35; wintun имеет IfType 53; у Radmin своего DNS нет
	ads := []netAdapter{
		{Name: "Radmin VPN", Desc: "Famatech Radmin VPN Ethernet Adapter", Up: true, Metric: 1, Gateways: ips("26.0.0.1"), DNS: ips("26.0.0.2"), DefRoute: true, RouteCost: 9257},
		{Name: "throne-tun", Desc: "sing-tun Tunnel", Up: true, Virtual: true, Metric: 1, DefRoute: true, DNS: ips("172.19.0.2")},
		{Name: "Brod", Desc: "Wintun Userspace Tunnel", Up: true, Virtual: true, Metric: 5, DNS: ips("10.77.77.1")},
		{Name: "TAP", Desc: "TAP-Windows Adapter V9", Up: true, Metric: 2, Gateways: ips("10.8.0.1"), DNS: ips("10.8.0.1")},
		{Name: "ZeroTier One", Desc: "ZeroTier Virtual Port", Up: true, Metric: 3, Gateways: ips("10.147.17.1"), DNS: ips("10.147.17.1")},
		{Name: "vEthernet (Default Switch)", Desc: "Hyper-V Virtual Ethernet Adapter", Up: true, Metric: 5, Gateways: ips("172.28.0.1"), DNS: ips("172.28.0.1")},
		{Name: "Ethernet", Desc: "Realtek PCIe GbE Family Controller", Up: true, Metric: 35, Gateways: ips("192.168.1.1"), DNS: ips("192.168.1.1"), DefRoute: true, RouteCost: 35},
	}
	phys := physicalAdapters(ads, "Brod")
	var names []string
	for _, a := range phys {
		names = append(names, a.Name)
	}
	if got := strings.Join(names, ","); got != "Ethernet,vEthernet (Default Switch)" {
		t.Fatalf("физические: %s (Hyper-V остаётся, но после физического; туннели отсечены)", got)
	}
	if got := pickSystemDNS(ads, "Brod", "10.77.77.1/30"); got != "192.168.1.1" {
		t.Fatalf("системный DNS: %q", got)
	}
	if got := len(gatewaysOf(ads, "Brod")); got != 2 {
		t.Fatalf("шлюзов %d", got)
	}
	// только виртуальный коммутатор Hyper-V (внешний switch держит адрес компьютера): не отсекается
	only := []netAdapter{{Name: "vEthernet (External)", Desc: "Hyper-V Virtual Ethernet Adapter", Up: true, Gateways: ips("192.168.1.1"), DNS: ips("192.168.1.1")}}
	if got := pickSystemDNS(only, "Brod", ""); got != "192.168.1.1" {
		t.Fatalf("внешний коммутатор Hyper-V: %q", got)
	}
}

func TestPhysicalAdaptersBestDefaultRoute(t *testing.T) {
	ads := []netAdapter{
		{Name: "Wi-Fi", Desc: "Intel Wi-Fi", Up: true, Metric: 25, Gateways: ips("192.168.0.1"), DefRoute: true, RouteCost: 50, DNS: ips("192.168.0.1")},
		{Name: "Ethernet", Desc: "Realtek", Up: true, Metric: 35, Gateways: ips("10.0.0.1"), DefRoute: true, RouteCost: 35, DNS: ips("10.0.0.1")},
		{Name: "Ethernet 2", Desc: "USB NIC", Up: true, Metric: 5, Gateways: ips("10.1.0.1"), DNS: ips("10.1.0.1")}, // метрика интерфейса меньше, но маршрута по умолчанию нет
	}
	phys := physicalAdapters(ads, "")
	if phys[0].Name != "Ethernet" || phys[1].Name != "Wi-Fi" || phys[2].Name != "Ethernet 2" {
		t.Fatalf("порядок: %+v", phys)
	}
	if got := pickSystemDNS(ads, "", ""); got != "10.0.0.1" {
		t.Fatalf("DNS у адаптера с лучшим маршрутом: %q", got)
	}
}

func TestScanOtherVPNIntercepts(t *testing.T) {
	eth := netAdapter{Name: "Ethernet", Desc: "Realtek PCIe GbE", Up: true, Metric: 35, Gateways: ips("192.168.1.1"), DefRoute: true, RouteCost: 35}
	radmin := netAdapter{Name: "Radmin VPN", Desc: "Famatech Radmin VPN Ethernet Adapter", Up: true, Metric: 1, Gateways: ips("26.0.0.1"), DefRoute: true, RouteCost: 9257}
	throne := netAdapter{Name: "throne-tun", Desc: "sing-tun Tunnel", Up: true, Virtual: true, Metric: 1, DefRoute: true, RouteCost: 1}
	procs := []string{"RvControlSvc.exe", "Throne.exe", "ThroneCore.exe"}

	// Radmin: процесс и адаптер есть, но маршрут по умолчанию у Ethernet: не перехватывает
	fs := scanOtherVPN([]string{"RvControlSvc.exe"}, []netAdapter{eth, radmin}, "Brod")
	if len(fs) != 1 || !strings.HasPrefix(fs[0].Text, "Radmin VPN") || fs[0].Intercepts || anyIntercepts(fs) {
		t.Fatalf("Radmin должен быть пассивным: %+v", fs)
	}
	// Throne: адаптер держит лучший маршрут
	fs = scanOtherVPN(procs, []netAdapter{eth, radmin, throne}, "Brod")
	if !anyIntercepts(fs) {
		t.Fatalf("Throne перехватывает: %+v", fs)
	}
	for _, f := range fs {
		if strings.HasPrefix(f.Text, "Radmin") && f.Intercepts {
			t.Fatalf("Radmin рядом с Throne всё равно пассивный: %+v", f)
		}
	}
	// таблицы маршрутов нет (не Windows): осторожно считаем перехватывающим
	e2, r2 := eth, radmin
	e2.DefRoute, r2.DefRoute = false, false
	if !anyIntercepts(scanOtherVPN([]string{"RvControlSvc.exe"}, []netAdapter{e2, r2}, "Brod")) {
		t.Fatal("без таблицы маршрутов прежнее поведение: перехватывает")
	}
	// процесс без адаптера (прокси-режим) считается перехватывающим
	if !anyIntercepts(scanOtherVPN([]string{"Hiddify.exe"}, []netAdapter{eth}, "Brod")) {
		t.Fatal("процесс без адаптера")
	}
	// detectOtherVPN отдаёт те же тексты
	if len(detectOtherVPN(procs, []netAdapter{eth, radmin, throne}, "Brod")) != len(scanOtherVPN(procs, []netAdapter{eth, radmin, throne}, "Brod")) {
		t.Fatal("detectOtherVPN расходится со scanOtherVPN")
	}
}

func TestReportFindingsUnderOtherVPN(t *testing.T) {
	mk := func(vpn []string, passive bool) *Report {
		r := &Report{OtherVPN: vpn, OtherVPNPassive: passive}
		for _, n := range []string{"a.example", "b.example", "c.example", "d.example"} {
			r.DNS = append(r.DNS, ReportDNS{Resolver: "system", Name: n, OK: false}, ReportDNS{Resolver: "doh-1.1.1.1", Name: n, OK: true})
		}
		return r
	}
	// чужой VPN, перехватывающий трафик: вывод «возможный артефакт», а не факт
	f := reportFindings(mk([]string{"Throne / NekoRay (адаптер)"}, false))
	if !reportHas(f, "Возможный артефакт чужого VPN") || reportHas(f, "DNS сети режется") {
		t.Fatalf("%v", f)
	}
	// без чужого VPN — прежний вывод
	f = reportFindings(mk(nil, false))
	if !reportHas(f, "DNS сети режется") || reportHas(f, "артефакт") {
		t.Fatalf("%v", f)
	}
	// Radmin и подобные: справка вместо предупреждения «недостоверны», выводы о DNS остаются фактами
	f = reportFindings(mk([]string{"Radmin VPN (адаптер)"}, true))
	if reportHas(f, "недостоверны") || !reportHas(f, "не перехватывает") || !reportHas(f, "DNS сети режется") {
		t.Fatalf("%v", f)
	}
}

// Данные приёмки Windows №12: Throne (sing-tun) держит трафик 77 маршрутами без 0.0.0.0/0; Radmin VPN — только 0.0.0.0/0 с метрикой 9256.
func TestScanOtherVPNBestPublic(t *testing.T) {
	eth := netAdapter{Name: "Ethernet", Desc: "Realtek PCIe GbE", Up: true, Metric: 25, DefRoute: true, RouteCost: 281, Gateways: ips("192.168.1.1")}
	radmin := netAdapter{Name: "Radmin VPN", Desc: "Famatech Radmin VPN Ethernet Adapter", Up: true, Metric: 1, DefRoute: true, RouteCost: 9257}
	throne := netAdapter{Name: "throne-tun", Desc: "sing-tun Tunnel", Up: true, Virtual: true, Metric: 0}
	procs := []string{"Throne.exe", "RvControlSvc.exe"}

	find := func(fs []vpnFound, label string) vpnFound {
		for _, f := range fs {
			if strings.HasPrefix(f.Text, label) {
				return f
			}
		}
		t.Fatalf("нет %q в %v", label, fs)
		return vpnFound{}
	}

	// GetBestInterfaceEx сработал: публичные адреса идут через throne-tun
	thr := throne
	thr.BestPublic = true
	eth.BestPublic = false
	fs := scanOtherVPN(procs, []netAdapter{eth, radmin, thr}, "Brod")
	if !find(fs, "Throne").Intercepts {
		t.Fatal("Throne с 77 маршрутами на throne-tun должен считаться перехватывающим")
	}
	if find(fs, "Radmin").Intercepts {
		t.Fatal("Radmin VPN с метрикой 9256 не перехватывает")
	}

	// Throne выключен, лучший интерфейс — Ethernet
	e2 := eth
	e2.BestPublic = true
	fs = scanOtherVPN([]string{"RvControlSvc.exe"}, []netAdapter{e2, radmin}, "Brod")
	if anyIntercepts(fs) {
		t.Fatal("лучший маршрут у Ethernet: Radmin не перехватывает")
	}

	// API не сработал (BestPublic нигде не выставлен): откат к маршруту по умолчанию. Throne без 0.0.0.0/0 — не держит (известное
	// ограничение прежней логики), Radmin — не лучший
	fs = scanOtherVPN(procs, []netAdapter{eth, radmin, throne}, "Brod")
	if find(fs, "Radmin").Intercepts {
		t.Fatal("откат: Radmin не должен перехватывать")
	}
	// ни маршрутов, ни API: осторожно «перехватывает»
	bare := []netAdapter{{Name: "throne-tun", Desc: "sing-tun Tunnel", Up: true, Virtual: true}}
	if !anyIntercepts(scanOtherVPN([]string{"Throne.exe"}, bare, "Brod")) {
		t.Fatal("без данных о маршрутах нужно считать, что перехватывает")
	}
}

func TestHoldsTraffic(t *testing.T) {
	a := netAdapter{BestPublic: true}
	if !holdsTraffic(a, nil, false, true) || holdsTraffic(netAdapter{DefRoute: true}, nil, true, true) {
		t.Fatal("при известном лучшем интерфейсе решает BestPublic, а не маршрут по умолчанию")
	}
}

func TestVPNTextsBySplitsInterceptors(t *testing.T) {
	fs := []vpnFound{{Text: "Radmin VPN (адаптер)", Intercepts: false}, {Text: "Throne (процесс, адаптер)", Intercepts: true}}
	if got := vpnTextsBy(fs, true); len(got) != 1 || got[0] != "Throne (процесс, адаптер)" {
		t.Fatalf("перехватывающие: %v", got)
	}
	if got := vpnTextsBy(fs, false); len(got) != 1 || got[0] != "Radmin VPN (адаптер)" {
		t.Fatalf("пассивные: %v", got)
	}
	r := &Report{OtherVPN: vpnTexts(fs), OtherVPNActive: vpnTextsBy(fs, true)}
	for _, line := range reportFindings(r) {
		if strings.Contains(line, "Radmin") && strings.Contains(line, "может перехватывать") {
			t.Fatalf("пассивный Radmin попал в предупреждение о перехвате: %s", line)
		}
	}
}

// Адрес DNS роутера или провайдера в отчёт не попадает (решение владельца 2026-12-02: отчёт без адресов).
func TestReportDoesNotCarrySystemDNS(t *testing.T) {
	b, err := json.Marshal(ReportNet{Adapters: 1, Gateway: "alive", Reach: "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "dns") {
		t.Fatalf("в JSON сети есть DNS: %s", b)
	}
	r := &Report{Net: ReportNet{Adapters: 1, Gateway: "alive", Reach: "ok"}}
	if txt := r.Text(); strings.Contains(txt, "системный DNS") {
		t.Fatalf("в тексте отчёта есть строка про системный DNS:\n%s", txt)
	}
}
