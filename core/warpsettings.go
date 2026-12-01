package core

import (
	"fmt"
	"net/netip"
	"regexp"
	"strconv"

	"brod/warp"
)

// Параметры встроенного WARP, заданные вручную (окно «Cloudflare WARP»). Пустое значение — умолчание. Применяются при создании ядра:
// после изменения VPN перезапускается так же, как после настроек туннеля.
const (
	SetWarpEndpoint = "warp.endpoint"  // адрес endpoint'а: IP или имя (по умолчанию engage.cloudflareclient.com; на Windows и Android IP)
	SetWarpPort     = "warp.port"      // порт endpoint'а (по умолчанию 2408)
	SetWarpMask     = "warp.mask"      // quic | dns | stun | sip | none
	SetWarpMTU      = "warp.mtu"       // 1000–1500 (по умолчанию 1280)
	SetWarpMaskHost = "warp.mask_host" // домен маскировки
	SetWarpBrowser  = "warp.browser"   // chrome | firefox | curl (только quic)
	// SetWarpTransport — транспорт WARP: wireguard (по умолчанию; WireGuard/AWG-endpoint) или masque (outbound masque, HTTP/3 с откатом на h2).
	// Под тегом «warp» в движке стоит тот или другой, поэтому цепочки (detour: warp) от выбора не зависят. Для masque нужен MASQUE-аккаунт
	// (brodctl warp masque register); без него WARP остаётся выключенным, а не откатывается на WireGuard молча.
	SetWarpTransport = "warp.transport"
	// Параметры транспорта MASQUE (читаются при создании ядра; MTU общий с WireGuard: warp.mtu). Пустое значение — умолчание из аккаунта и движка.
	SetWarpMasqueSNI   = "warp.masque_sni"   // имя в TLS ClientHello (по умолчанию движок шлёт www.cloudflare.com)
	SetWarpMasqueVHTTP = "warp.masque_vhttp" // auto (h3 с откатом на h2) | h3 | h2
	SetWarpMasqueHost  = "warp.masque_host"  // адрес эндпоинта MASQUE вместо выданного аккаунтом: IP или имя
	SetWarpMasquePort  = "warp.masque_port"  // порт эндпоинта MASQUE (по умолчанию 443)
)

// Значения SetWarpTransport.
const (
	WarpTransportWireGuard = "wireguard"
	WarpTransportMasque    = "masque"
)

func warpTransportSetting(v string) error {
	switch v {
	case "", WarpTransportWireGuard, WarpTransportMasque:
		return nil
	}
	return fmt.Errorf("%w: транспорт WARP: wireguard | masque", ErrInvalid)
}

func warpMasqueSNISetting(v string) error  { return warpHostValue(v, "SNI MASQUE") }
func warpMasqueHostSetting(v string) error { return warpHostValue(v, "адрес MASQUE") }

func warpMasqueVHTTPSetting(v string) error {
	switch v {
	case "", "auto", "h3", "h2":
		return nil
	}
	return fmt.Errorf("%w: версия HTTP для MASQUE: auto | h3 | h2", ErrInvalid)
}

func warpMasquePortSetting(v string) error {
	if v == "" {
		return nil
	}
	if n, err := strconv.Atoi(v); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%w: порт MASQUE: число от 1 до 65535", ErrInvalid)
	}
	return nil
}

// warpMasqueKeys — параметры MASQUE, которые окно WARP показывает и меняет одной записью (SetWarpMasqueParams).
var warpMasqueKeys = []string{SetWarpMasqueSNI, SetWarpMasqueVHTTP, SetWarpMasqueHost, SetWarpMasquePort}

// WarpTransportOf нормализует значение: пустое и незнакомое — wireguard.
func WarpTransportOf(v string) string {
	if v == WarpTransportMasque {
		return WarpTransportMasque
	}
	return WarpTransportWireGuard
}

// warpMasque: выбран транспорт MASQUE.
func (c *Core) warpMasque() bool { return WarpTransportOf(c.cfg.WarpTransport) == WarpTransportMasque }

// warpAccountForTransport оставляет аккаунт, только если в нём есть данные выбранного транспорта.
func warpAccountForTransport(acc *warp.Account, transport string) *warp.Account {
	if acc == nil {
		return nil
	}
	if WarpTransportOf(transport) == WarpTransportMasque {
		if !acc.HasMasque() {
			return nil
		}
	} else if !acc.HasWireGuard() {
		return nil
	}
	return acc
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

func warpHostValue(v, what string) error {
	if v == "" {
		return nil
	}
	if _, err := netip.ParseAddr(v); err == nil {
		return nil
	}
	if !hostRe.MatchString(v) {
		return fmt.Errorf("%w: %s: нужен IP-адрес или имя хоста", ErrInvalid, what)
	}
	return nil
}

func warpEndpointSetting(v string) error { return warpHostValue(v, "адрес WARP") }
func warpMaskHostSetting(v string) error { return warpHostValue(v, "домен маскировки") }

func warpPortSetting(v string) error {
	if v == "" {
		return nil
	}
	if n, err := strconv.Atoi(v); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%w: порт WARP: число от 1 до 65535", ErrInvalid)
	}
	return nil
}

func warpMTUSetting(v string) error {
	if v == "" {
		return nil
	}
	if n, err := strconv.Atoi(v); err != nil || n < 1000 || n > 1500 {
		return fmt.Errorf("%w: MTU WARP: число от 1000 до 1500", ErrInvalid)
	}
	return nil
}

func warpMaskSetting(v string) error {
	switch v {
	case "", "quic", "dns", "stun", "sip", "none":
		return nil
	}
	return fmt.Errorf("%w: маскировка WARP: quic | dns | stun | sip | none", ErrInvalid)
}

func warpBrowserSetting(v string) error {
	switch v {
	case "", "chrome", "firefox", "curl":
		return nil
	}
	return fmt.Errorf("%w: браузер маскировки: chrome | firefox | curl", ErrInvalid)
}

// applyWarpSettings накладывает ручные параметры WARP из настроек на конфигурацию ядра.
func applyWarpSettings(cfg *Config, get func(key string) string) {
	if v := get(SetWarpEndpoint); v != "" {
		cfg.WarpEndpoint = v
	}
	if v := get(SetWarpPort); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.WarpPort = uint16(n)
		}
	}
	if v := get(SetWarpMask); v != "" {
		cfg.WarpMask = v
	}
	if v := get(SetWarpMTU); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.WarpMTU = uint32(n)
		}
	}
	if v := get(SetWarpMaskHost); v != "" {
		cfg.WarpMaskHost = v
	}
	if v := get(SetWarpBrowser); v != "" {
		cfg.WarpBrowser = v
	}
	if v := get(SetWarpMasqueSNI); v != "" {
		cfg.WarpMasqueSNI = v
	}
	if v := get(SetWarpMasqueVHTTP); v != "" {
		cfg.WarpMasqueVHTTP = v
	}
	if v := get(SetWarpMasqueHost); v != "" {
		cfg.WarpMasqueHost = v
	}
	if v := get(SetWarpMasquePort); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.WarpMasquePort = uint16(n)
		}
	}
	if v := get(SetWarpTransport); v != "" {
		cfg.WarpTransport = WarpTransportOf(v)
	}
}
