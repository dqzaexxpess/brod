package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Сведения о сети компьютера для диагностики и отчёта: активные адаптеры, шлюзы, DNS-серверы, чужие VPN. Только чтение, без запуска внешних
// программ и без привилегий. Платформенный сбор — в sysnet_windows.go и sysnet_other.go; здесь чистая логика (проверяется тестами на любой ОС).

// netAdapter — сетевой адаптер так, как его отдаёт система.
type netAdapter struct {
	Name     string // имя в «Сетевых подключениях»; пользователь может переименовать, наружу не выводится
	Desc     string // описание драйвера («Wintun Userspace Tunnel», «TAP-Windows Adapter V9»)
	Up       bool
	Loopback bool
	Tunnel   bool   // системный туннельный тип (Teredo, 6to4 и т. п.), не VPN
	Virtual  bool   // тип интерфейса «программный» (IfType 53, PROP_VIRTUAL): wintun, sing-tun и подобные
	Metric   uint32 // метрика интерфейса (IPv4)
	DefRoute bool   // у адаптера есть маршрут по умолчанию 0.0.0.0/0 (из таблицы маршрутов)
	// RouteCost — суммарная метрика маршрута по умолчанию (метрика маршрута + метрика интерфейса); осмыслена только при DefRoute.
	// Меньше — предпочтительнее: по ней система выбирает, через какой адаптер идёт интернет.
	RouteCost uint32
	// BestPublic — через этот адаптер система реально направляет трафик к публичным адресам (GetBestInterfaceEx для 1.1.1.1, 8.8.8.8, 9.9.9.9).
	// Ловит VPN, которые не ставят 0.0.0.0/0, а покрывают адресное пространство десятками маршрутов (Throne / sing-tun).
	BestPublic bool
	Gateways   []net.IP

	DNS []net.IP
}

// listAdapters и listProcesses подменяются в тестах.
var (
	listAdapters  = osAdapters
	listProcesses = osProcesses
)

// bounded выполняет f с потолком по времени: системный вызов, который завис, не должен подвесить отчёт.
func bounded[T any](d time.Duration, f func() T) (v T, ok bool) {
	ch := make(chan T, 1)
	go func() { ch <- f() }()
	select {
	case v = <-ch:
		return v, true
	case <-time.After(d):
		return v, false
	}
}

func adaptersBounded() []netAdapter {
	v, _ := bounded(3*time.Second, listAdapters)
	return v
}

func processesBounded() []string {
	v, _ := bounded(3*time.Second, listProcesses)
	return v
}

// tunPrefix возвращает сеть собственного TUN (10.77.77.0/30 по умолчанию), чтобы не принять его DNS за системный.
func tunPrefix(addr string) *net.IPNet {
	if _, n, err := net.ParseCIDR(addr); err == nil {
		return n
	}
	return nil
}

// usableDNS — адрес годится как DNS системы: не loopback, не link-local и устаревший site-local fec0::/10 (его Windows подставляет
// интерфейсам без IPv6-DNS), не нулевой, не из подсети собственного TUN.
func usableDNS(ip net.IP, tun *net.IPNet) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
		return false
	}
	if ip.To4() == nil && len(ip) == net.IPv6len && ip[0] == 0xfe && ip[1]&0xc0 == 0xc0 {
		return false
	}
	return tun == nil || !tun.Contains(ip)
}

// vpnAdapterMarks — подстроки имени или описания, по которым адаптер считается туннелем или виртуальной сетью, а не физическим подключением.
// IfType 131 (Tunnel) отсекает только системные туннели (Teredo, 6to4), а wintun и sing-tun, TAP, Radmin, ZeroTier и подобные
// имеют тип Ethernet или PROP_VIRTUAL, поэтому по типу их не узнать.
var vpnAdapterMarks = []string{"wintun", "sing-tun", "singbox", "tap-windows", "tap-win32", "tun/tap", "virtual tunnel", "ovpn-dco", "openvpn", "wireguard", "amneziawg",
	"radmin", "zerotier", "hamachi", "tailscale", "nordlynx", "wintun userspace"}

// hostVirtMarks — виртуальные коммутаторы и сети гипервизоров. Исключать их нельзя: при внешнем коммутаторе Hyper-V именно vEthernet
// держит адрес и шлюз компьютера. Поэтому они не отсекаются, а уходят в конец очереди (физический адаптер, если он есть, предпочтительнее).
var hostVirtMarks = []string{"vethernet", "hyper-v", "vmware", "virtualbox", "vmnet", "host-only"}

func adapterHay(a netAdapter) string { return strings.ToLower(a.Name + " " + a.Desc) }

// isVPNAdapter — адаптер туннеля или чужой VPN (по типу интерфейса, описанию драйвера или имени), но не физическое подключение.
func isVPNAdapter(a netAdapter) bool {
	if a.Virtual {
		return true
	}
	hay := adapterHay(a)
	for _, m := range vpnAdapterMarks {
		if strings.Contains(hay, m) {
			return true
		}
	}
	for _, s := range vpnSigs {
		for _, sub := range s.Adapters {
			if strings.Contains(hay, sub) {
				return true
			}
		}
	}
	return false
}

func isHostVirtual(a netAdapter) bool {
	hay := adapterHay(a)
	for _, m := range hostVirtMarks {
		if strings.Contains(hay, m) {
			return true
		}
	}
	return false
}

// adapterRank — порядок предпочтения адаптера: 0 — держит маршрут по умолчанию, 1 — есть шлюз, 2 — ни того, ни другого; виртуальные
// сети гипервизора получают +3 (после всех физических). Второе значение — стоимость внутри ранга.
func adapterRank(a netAdapter) (rank int, cost uint32) {
	switch {
	case a.DefRoute:
		rank, cost = 0, a.RouteCost
	case len(a.Gateways) > 0:
		rank, cost = 1, a.Metric
	default:
		rank, cost = 2, a.Metric
	}
	if isHostVirtual(a) {
		rank += 3
	}
	return
}

// physicalAdapters возвращает действующие адаптеры, пригодные как «физические»: не loopback, не системный туннель, не собственный TUN и не
// туннель/VPN других программ (wintun, TAP, Radmin и т. п.; см. isVPNAdapter). Лучший первым: сначала тот, через кого идёт маршрут по
// умолчанию (по суммарной метрике), затем со шлюзом, потом остальные; виртуальные сети гипервизоров в конце.
func physicalAdapters(ads []netAdapter, tunName string) []netAdapter {
	var out []netAdapter
	for _, a := range ads {
		if !a.Up || a.Loopback || a.Tunnel || (tunName != "" && strings.EqualFold(a.Name, tunName)) || isVPNAdapter(a) {
			continue
		}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, ci := adapterRank(out[i])
		rj, cj := adapterRank(out[j])
		if ri != rj {
			return ri < rj
		}
		return ci < cj
	})
	return out
}

// pickSystemDNS выбирает DNS-сервер системы из настроек адаптеров (для Windows, где нет /etc/resolv.conf): первый пригодный у лучшего
// адаптера; сначала IPv4, IPv6 — только если IPv4 нет нигде.
func pickSystemDNS(ads []netAdapter, tunName, tunAddr string) string {
	tun := tunPrefix(tunAddr)
	phys := physicalAdapters(ads, tunName)
	v6 := ""
	for _, a := range phys {
		for _, ip := range a.DNS {
			if !usableDNS(ip, tun) {
				continue
			}
			if ip.To4() != nil {
				return ip.String()
			}
			if v6 == "" {
				v6 = ip.String()
			}
		}
	}
	return v6
}

// gatewaysOf — IPv4-шлюзы физических адаптеров без повторов.
func gatewaysOf(ads []netAdapter, tunName string) []net.IP {
	var out []net.IP
	seen := map[string]bool{}
	for _, a := range physicalAdapters(ads, tunName) {
		for _, g := range a.Gateways {
			if g.To4() != nil && !g.IsUnspecified() && !seen[g.String()] {
				seen[g.String()] = true
				out = append(out, g)
			}
		}
	}
	return out
}

// ---- чужие VPN ----

type vpnSig struct {
	Label    string
	Procs    []string // начало имени процесса (без .exe, в нижнем регистре)
	Adapters []string // подстрока имени или описания адаптера (в нижнем регистре)
}

var vpnSigs = []vpnSig{
	{"Hiddify", []string{"hiddify"}, []string{"hiddify"}},
	{"Throne / NekoRay", []string{"throne", "nekoray", "nekobox"}, []string{"throne", "nekoray", "nekobox"}},
	{"Radmin VPN", []string{"rvcontrolsvc", "rvrvpngui", "radmin vpn"}, []string{"radmin vpn"}},
	{"WireGuard", []string{"wireguard"}, []string{"wireguard"}},
	{"OpenVPN", []string{"openvpn"}, []string{"openvpn", "tap-windows", "ovpn-dco"}},
	{"Outline", []string{"outline"}, []string{"outline"}},
	{"Amnezia", []string{"amnezia"}, []string{"amnezia"}},
	{"v2ray / Xray", []string{"v2ray", "xray"}, []string{"v2ray", "xray", "singbox_tun"}},
	{"sing-box", []string{"sing-box"}, []string{"sing-box"}},
	{"Clash / Mihomo", []string{"clash", "mihomo", "verge-mihomo", "flclash"}, []string{"clash", "mihomo"}},
	{"Karing", []string{"karing"}, []string{"karing"}},
	{"Cloudflare WARP (официальный клиент)", []string{"warp-svc", "cloudflare warp"}, []string{"cloudflarewarp", "cloudflare warp"}},
	{"Tailscale", []string{"tailscaled", "tailscale-ipn"}, []string{"tailscale"}},
	{"ZeroTier", []string{"zerotier"}, []string{"zerotier"}},
	{"Hamachi", []string{"hamachi"}, []string{"hamachi"}},
	{"NordVPN", []string{"nordvpn"}, []string{"nordvpn", "nordlynx"}},
	{"ExpressVPN", []string{"expressvpn"}, []string{"expressvpn"}},
	{"ProtonVPN", []string{"protonvpn"}, []string{"protonvpn", "proton vpn"}},
	{"Mullvad", []string{"mullvad"}, []string{"mullvad"}},
	{"Windscribe", []string{"windscribe"}, []string{"windscribe"}},
	{"Surfshark", []string{"surfshark"}, []string{"surfshark"}},
	{"Psiphon", []string{"psiphon"}, []string{"psiphon"}},
}

// genericTun — драйверы виртуальных адаптеров, которыми пользуются многие VPN: если адаптер есть, а по имени продукт не узнан.
var genericTun = []string{"wintun", "tap-windows", "wireguard", "tun/tap", "virtual tunnel"}

// vpnFound — найденный чужой VPN.
type vpnFound struct {
	Text string // «Продукт (процесс hiddify.exe, адаптер)»
	// Intercepts — похоже, что VPN перехватывает трафик: у него есть процесс без адаптера (прокси-режим) либо его адаптер держит лучший
	// маршрут по умолчанию. Если таблицы маршрутов нет (не Windows, вызов не удался), считаем, что перехватывает: прежнее осторожное поведение.
	Intercepts bool
}

// holdsTraffic: адаптер a перехватывает трафик в интернет. Приоритет у фактического лучшего маршрута до публичных адресов (bestKnown —
// удалось ли его получить хотя бы для одного адаптера): он верен и для VPN с наборами маршрутов вместо 0.0.0.0/0. Иначе решает маршрут по
// умолчанию (routeKnown — известна ли таблица маршрутов), а без неё — прежнее осторожное «перехватывает».
func holdsTraffic(a netAdapter, phys []netAdapter, routeKnown, bestKnown bool) bool {
	if bestKnown {
		return a.BestPublic
	}
	if !routeKnown {
		return true
	}
	if !a.DefRoute {
		return false
	}
	for _, p := range phys {
		if p.DefRoute && p.RouteCost < a.RouteCost {
			return false
		}
	}
	return true
}

// scanOtherVPN ищет чужие VPN по процессам и адаптерам и сразу оценивает, перехватывает ли каждый из них трафик. Выводятся только названия
// продуктов, имена исполняемых файлов из таблицы и описания драйверов: ни путей, ни переименованных пользователем имён, ни адресов. Свой TUN
// (ownTun) и процессы Brod не учитываются.
func scanOtherVPN(procs []string, ads []netAdapter, ownTun string) []vpnFound {
	type hit struct {
		procs    map[string]bool
		adapter  bool
		holdsAny bool
	}
	hits := map[string]*hit{}
	get := func(l string) *hit {
		if hits[l] == nil {
			hits[l] = &hit{procs: map[string]bool{}}
		}
		return hits[l]
	}
	for _, p := range procs {
		base := strings.ToLower(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(p)), ".exe"))
		if base == "" {
			continue
		}
		for _, s := range vpnSigs {
			for _, pre := range s.Procs {
				if strings.HasPrefix(base, pre) {
					get(s.Label).procs[base+".exe"] = true
				}
			}
		}
	}
	phys := physicalAdapters(ads, ownTun)
	routeKnown, bestKnown := false, false
	for _, a := range ads {
		routeKnown = routeKnown || a.DefRoute
		bestKnown = bestKnown || a.BestPublic
	}
	type gen struct {
		desc  string
		holds bool
	}
	var generic []gen
	for _, a := range ads {
		if !a.Up || a.Loopback || a.Tunnel || (ownTun != "" && strings.EqualFold(a.Name, ownTun)) {
			continue
		}
		holds := holdsTraffic(a, phys, routeKnown, bestKnown)
		hay := adapterHay(a)
		matched := false
		for _, s := range vpnSigs {
			for _, sub := range s.Adapters {
				if strings.Contains(hay, sub) {
					h := get(s.Label)
					h.adapter = true
					h.holdsAny = h.holdsAny || holds
					matched = true
				}
			}
		}
		if !matched {
			d := strings.ToLower(a.Desc)
			for _, g := range genericTun {
				if strings.Contains(d, g) && a.Desc != "" {
					generic = append(generic, gen{a.Desc, holds})
					break
				}
			}
		}
	}
	var out []vpnFound
	for l, h := range hits {
		var parts []string
		var ps []string
		for p := range h.procs {
			ps = append(ps, p)
		}
		sort.Strings(ps)
		if len(ps) > 0 {
			parts = append(parts, "процесс "+strings.Join(ps, ", "))
		}
		if h.adapter {
			parts = append(parts, "адаптер")
		}
		// адаптер есть и маршрут по умолчанию у физического — не перехватывает (Radmin VPN, ZeroTier: свои подсети); процесс без адаптера
		// может быть прокси-режимом, его не исключаем
		out = append(out, vpnFound{fmt.Sprintf("%s (%s)", l, strings.Join(parts, ", ")), !h.adapter || h.holdsAny})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Text < out[j].Text })
	sort.Slice(generic, func(i, j int) bool { return generic[i].desc < generic[j].desc })
	last := ""
	for _, g := range generic {
		if g.desc != last {
			out = append(out, vpnFound{fmt.Sprintf("неопознанный виртуальный адаптер (%s)", g.desc), g.holds})
		}
		last = g.desc
	}
	return out
}

// detectOtherVPN возвращает названия найденных чужих VPN (см. scanOtherVPN).
func detectOtherVPN(procs []string, ads []netAdapter, ownTun string) []string {
	var out []string
	for _, f := range scanOtherVPN(procs, ads, ownTun) {
		out = append(out, f.Text)
	}
	return out
}

// anyIntercepts: хотя бы один из найденных VPN, похоже, перехватывает трафик.
func anyIntercepts(fs []vpnFound) bool {
	for _, f := range fs {
		if f.Intercepts {
			return true
		}
	}
	return false
}

// vpnTextsBy: тексты найденных VPN с заданным признаком перехвата (true — перехватывающие, false — пассивные адаптеры вроде Radmin).
func vpnTextsBy(fs []vpnFound, intercepts bool) []string {
	var out []string
	for _, f := range fs {
		if f.Intercepts == intercepts {
			out = append(out, f.Text)
		}
	}
	return out
}

func vpnTexts(fs []vpnFound) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Text)
	}
	return out
}

// otherVPNNote — предупреждение для выводов отчёта и диагностики (VPN перехватывает трафик или это неизвестно).
func otherVPNNote(found []string) string {
	if len(found) == 0 {
		return ""
	}
	return "Найден другой VPN или виртуальный адаптер: " + strings.Join(found, "; ") +
		". Он может перехватывать трафик и DNS, поэтому результаты этого отчёта могут быть недостоверны: выключите его и повторите проверку."
}

// otherVPNPassiveNote — справка, когда чужие адаптеры найдены, но маршрут по умолчанию у физического подключения.
func otherVPNPassiveNote(found []string) string {
	if len(found) == 0 {
		return ""
	}
	return "Найден виртуальный адаптер другой программы: " + strings.Join(found, "; ") +
		". Маршрут по умолчанию у него не лучший, интернет-трафик он, судя по таблице маршрутов, не перехватывает; на результаты это, скорее всего, не влияет."
}

// ---- «сети нет совсем» и «выборочная блокировка» ----

// Состояние шлюза.
const (
	gwNone    = "none"   // нет активного подключения со шлюзом
	gwAlive   = "alive"  // шлюз ответил (в том числе отказом в соединении: значит, хост жив)
	gwSilent  = "silent" // шлюз есть, но не ответил ни на один порт
	gwUnknown = ""       // не проверялось
)

// Классы доступности.
const (
	reachOK      = "ok"
	reachNone    = "none"    // нет связи ни с шлюзом, ни с публичными адресами
	reachUplink  = "uplink"  // шлюз жив, наружу не проходит ничего
	reachPartial = "partial" // часть направлений доступна, часть нет
)

// classifyReach различает «сети нет совсем» и «выборочную блокировку» по результатам проверок связи и состоянию шлюза.
// failed — подписи проверок, которые не прошли. Пустой класс — проверок не было.
func classifyReach(gw string, ok, total int, failed []string) (class, text string) {
	if total <= 0 {
		return "", ""
	}
	switch {
	case ok == total:
		return reachOK, ""
	case ok == 0 && gw == gwNone:
		return reachNone, fmt.Sprintf("Сети нет совсем: нет активного подключения со шлюзом, и ни один публичный адрес не отвечает (0 из %d). Проверьте кабель, Wi-Fi и роутер.", total)
	case ok == 0 && gw == gwSilent:
		return reachNone, fmt.Sprintf("Похоже, сети нет совсем: не отвечают ни локальный шлюз (роутер), ни публичные адреса (0 из %d). Проверьте Wi-Fi, кабель и роутер. Шлюз проверяется по TCP, редкий роутер молчит и при живой сети, но вместе с нулём на публичных адресах это почти наверняка обрыв.", total)
	case ok == 0 && gw == gwAlive:
		return reachUplink, fmt.Sprintf("Роутер отвечает, но наружу не проходит ничего (0 из %d проверок): нет прямого TCP до публичных адресов. Либо у провайдера нет интернета, либо весь внешний трафик режется. Это не выборочная блокировка.", total)
	case ok == 0:
		return reachNone, fmt.Sprintf("Нет прямого TCP до публичных адресов (0 из %d проверок): прямой интернет в этой сети ограничен или программе закрыт доступ к сети.", total)
	default:
		l := strings.Join(failed, ", ")
		return reachPartial, fmt.Sprintf("Выборочная блокировка: часть направлений доступна (%d из %d), часть нет (%s). Сеть работает, режутся отдельные адреса или сервисы.", ok, total, l)
	}
}

// isRefused — соединение отвергнуто хостом: значит, хост жив и отвечает. На Windows текст ошибки локализован, поэтому по коду
// (WSAECONNREFUSED = 10061), а не по тексту.
func isRefused(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var en syscall.Errno
	return errors.As(err, &en) && uintptr(en) == 10061
}

// probeGateways проверяет шлюзы TCP-соединением (ICMP без привилегий недоступен): успех или отказ — шлюз жив.
func probeGateways(ctx context.Context, gws []net.IP) string {
	if len(gws) == 0 {
		return gwNone
	}
	var wg sync.WaitGroup
	alive := make(chan struct{}, len(gws)*3)
	for _, g := range gws {
		for _, port := range []string{"53", "80", "443"} {
			addr := net.JoinHostPort(g.String(), port)
			wg.Add(1)
			go func() {
				defer wg.Done()
				cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				defer cancel()
				var d net.Dialer
				cn, err := d.DialContext(cctx, "tcp", addr)
				if err == nil {
					cn.Close()
					alive <- struct{}{}
				} else if isRefused(err) {
					alive <- struct{}{}
				}
			}()
		}
	}
	wg.Wait()
	if len(alive) > 0 {
		return gwAlive
	}
	return gwSilent
}
