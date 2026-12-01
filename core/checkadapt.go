package core

import (
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"brod/prober"
)

// Адаптация проверок к массовым таймаутам (настройка check.adaptive).
//
//	off (по умолчанию, поведение как раньше) — ничего не меняется;
//	auto — если круг проверок почти целиком упёрся в таймауты (сеть режет прямые подключения к узлам), то на ближайшие
//	       massTimeoutHold проверки идут иначе: вперёд узлы «за CDN» (транспорт ws/httpupgrade/grpc/xhttp с TLS) и узлы с российскими
//	       адресами (из встроенных белых списков операторов), а таймаут одной пробы сокращается вдвое (не меньше 6 с), чтобы мёртвые
//	       узлы не съедали круг. Первый же круг с нормальными результатами возвращает прежний режим.
const (
	SetCheckAdaptive = "check.adaptive"
	CheckAdaptiveOff = "off"
	CheckAdaptiveOn  = "auto"
)

const (
	massMinChecked  = 30               // меньше проверенных узлов — вывода о массовых таймаутах не делаем
	massTimeoutPart = 0.8              // доля таймаутов среди проверенных узлов за круг
	massMaxOKPart   = 0.05             // и доля живых не больше этой
	massTimeoutHold = 20 * time.Minute // сколько режим держится без новых подтверждений
	adaptiveMinTO   = 6 * time.Second  // нижний предел сокращённого таймаута пробы
	cdnBoost        = 500.0            // добавка к баллу узла за CDN (баллы истории и класса — десятки и сотни; избранные +2000)
)

func checkAdaptiveSetting(v string) error {
	switch v {
	case CheckAdaptiveOff, CheckAdaptiveOn:
		return nil
	}
	return fmt.Errorf("%w: ожидается off или auto", ErrInvalid)
}

func (c *Core) adaptiveOn() bool {
	v, _, _ := c.st.Setting(SetCheckAdaptive)
	return v == CheckAdaptiveOn
}

// adaptiveBoostOn — режим включён настройкой и сейчас действует (недавно были массовые таймауты).
func (c *Core) adaptiveBoostOn(now time.Time) bool {
	return c.massTimeoutUntil.Load() > now.UnixNano() && c.adaptiveOn()
}

// checkTimeoutNow — таймаут пробы одного узла: прежний, а в режиме массовых таймаутов вдвое короче (не меньше adaptiveMinTO и не больше прежнего).
func (c *Core) checkTimeoutNow(adaptive bool) time.Duration {
	to := c.cfg.CheckTimeout
	if adaptive && c.massTimeoutUntil.Load() > c.cfg.Now().UnixNano() {
		if h := max(to/2, adaptiveMinTO); h < to {
			return h
		}
	}
	return to
}

// noteRoundResult считает итоги проверок по ходу круга; если первые ≥30 узлов подряд почти все упёрлись в таймаут, режим включается сразу,
// не дожидаясь конца круга (круг при массовых таймаутах длится десятки минут).
func (c *Core) noteRoundResult(res []prober.Result, checked, ok, timeout *atomic.Int64) {
	for _, r := range res {
		if r.Level != 2 || r.Class == prober.ClassCanceled {
			continue
		}
		n := checked.Add(1)
		if r.OK {
			ok.Add(1)
		} else if r.Class == prober.ClassTimeout {
			timeout.Add(1)
		}
		if n >= massMinChecked && massTimeouts(int(n), int(ok.Load()), int(timeout.Load())) {
			c.massTimeoutUntil.Store(c.cfg.Now().Add(massTimeoutHold).UnixNano())
		}
	}
}

// massTimeouts: проверено checked узлов, живых ok, таймаутов timeout — это массовые таймауты.
func massTimeouts(checked, ok, timeout int) bool {
	return checked >= massMinChecked && float64(timeout) >= massTimeoutPart*float64(checked) && float64(ok) <= massMaxOKPart*float64(checked)
}

// evaluateRound по итогам круга включает режим (и продлевает его) либо выключает, если круг был нормальным. Возвращает пояснение для журнала.
func (c *Core) evaluateRound(rep CheckReport, now time.Time) string {
	to := rep.Fails[string(prober.ClassTimeout)]
	switch {
	case massTimeouts(rep.Checked, rep.OK, to):
		c.massTimeoutUntil.Store(now.Add(massTimeoutHold).UnixNano())
		return "; массовые таймауты: дальше вперёд узлы за CDN и с российскими адресами, таймаут пробы сокращён"
	case rep.Checked >= massMinChecked && c.massTimeoutUntil.Load() != 0:
		c.massTimeoutUntil.Store(0)
		return "; массовые таймауты прошли, прежний порядок проверок"
	}
	return ""
}

// isCDNClass — класс узла «<протокол>/<транспорт>/tls» с транспортом, который обычно ставят за CDN (Cloudflare, Gcore и т. п.).
func isCDNClass(cls string) bool {
	parts := strings.Split(cls, "/")
	if len(parts) != 3 || parts[2] != "tls" {
		return false
	}
	switch parts[1] {
	case "ws", "httpupgrade", "grpc", "xhttp", "splithttp":
		return true
	}
	return false
}

// isWGClass — узел WireGuard (в том числе AmneziaWG): оба идут по UDP на адрес сервера.
func isWGClass(cls string) bool {
	p := protoOfClass(cls)
	return p == "wireguard" || p == "awg" || p == "amneziawg"
}

// wgNeedsV6 — узел WireGuard с IPv6-литералом вместо адреса сервера: без IPv6 у хоста до него не достучаться (wsasendmsg: unreachable network).
func wgNeedsV6(class, server string) bool {
	a, err := netip.ParseAddr(strings.Trim(server, "[]"))
	return err == nil && isWGClass(class) && !a.Is4() && !a.Is4In6()
}

// hostIPv6 сообщает, есть ли у компьютера глобальный IPv6 (адрес не link-local и не ULA). Результат на минуту кэшируется;
// подменяется в тестах.
var hostIPv6 = func() bool {
	hostV6.mu.Lock()
	defer hostV6.mu.Unlock()
	if time.Since(hostV6.at) < time.Minute && !hostV6.at.IsZero() {
		return hostV6.v
	}
	hostV6.v, hostV6.at = detectHostIPv6(), time.Now()
	return hostV6.v
}

var hostV6 struct {
	mu sync.Mutex
	at time.Time
	v  bool
}

func detectHostIPv6() bool {
	if runtime.GOOS == "android" {
		return true // список адресов на Android неполон (ограничения netlink): ничего не отбрасываем
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return true // не знаем: ничего не отбрасываем
	}
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() == nil && ipn.IP.IsGlobalUnicast() && !ipn.IP.IsPrivate() {
			return true
		}
	}
	return false
}
