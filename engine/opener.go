package engine

// QUIC Opener: пакет-приманка перед первым пакетом QUIC (настройка quic.opener). Это механизм lx.sniff_guard движка (метод quic.decoy_first_byte):
// перед рукопожатием QUIC в тот же сокет уходит датаграмма из одного нулевого байта; сервер QUIC отбрасывает её (нет «фиксированного бита»),
// а наблюдатель на пути видит первым пакет, не похожий на QUIC Initial. Закрывает hysteria2 и tuic (masque в белом списке узлов Brod нет); на других узлах ничего не меняет.
//
// Узлы Brod создаются уже после запуска движка (Add, NewProbe), а охраняемые узлы lx берёт из конфига на старте. Поэтому нужен патч движка
// patches/lx/0013 (Guard.RegisterNode): узел регистрируется по тегу перед созданием, и пробы получают тот же вариант, что боевые узлы.
// Без патча (старая сборка движка) возможность недоступна: OpenerActive возвращает false, узлы работают как раньше.

import (
	"strings"

	"github.com/sagernet/sing-box/common/lxsniffguard"
	"github.com/sagernet/sing/common/json"
)

// Значения настройки quic.opener.
const (
	OpenerOff    = "off"     // по умолчанию: движок работает как раньше
	OpenerAuto   = "auto"    // приманка включается после сбоя: быстрый отказ рукопожатия повторяется с приманкой, при успехе путь запоминается (до перезапуска)
	OpenerAutoV2 = "auto_v2" // как auto, но приманка другого вида: датаграмма 1200 байт, похожая на Initial QUIC версии 2 (метод движка decoy_quic_v2)
	OpenerOnV2   = "on_v2"   // как on, с той же приманкой v2
	// OpenerAutoInit и OpenerOnInit: приманка — настоящий защищённый Initial QUIC v1 с безобидным именем в ClientHello (метод движка decoy_quic_initial, патч 0018):
	// DPI, который расшифровывает Initial, читает чужое имя; сервер отбрасывает пакет (соединения с таким id у него нет). Идея fake_quic из zapret2
	OpenerAutoInit = "auto_init"
	OpenerOnInit   = "on_init"
	OpenerOn       = "on" // приманка перед каждым рукопожатием QUIC на прямом пути; при сбое с ней движок один раз повторяет без неё и запоминает результат
)

// openerTypes — типы узлов, которые охраняет Opener: те, чьё рукопожатие идёт поверх QUIC. hysteria2 с Salamander не берём: его первый пакет
// и так не похож на QUIC, приманка ничего не добавляет. masque в nodeopts не разрешён (узлов такого типа Brod не создаёт); WireGuard/AmneziaWG (WARP) намеренно вне охвата.
var openerTypes = []string{"hysteria2", "tuic"}

// NormalizeOpener приводит значение настройки к off | auto | on; пустое — off. ok=false для незнакомого значения.
func NormalizeOpener(v string) (mode string, ok bool) {
	switch s := strings.ToLower(strings.TrimSpace(v)); s {
	case "", OpenerOff:
		return OpenerOff, true
	case OpenerAuto, OpenerOn, OpenerAutoV2, OpenerOnV2, OpenerAutoInit, OpenerOnInit:
		return s, true
	}
	return "", false
}

// Пределы формы приманки: те же, что проверяет движок (патч 0015, option.LXSniffGuardMaxDecoys и LXSniffGuardMin/MaxDecoyBytes).
const (
	OpenerMaxCount = 8    // quic.decoy_count: 1..8
	OpenerMinLen   = 32   // quic.decoy_length: 32..1472 (только у методов v2)
	OpenerMaxLen   = 1472 // самая длинная датаграмма, помещающаяся в MTU 1500 по IPv4
	OpenerMinInit  = 1200 // quic.decoy_length у decoy_quic_initial: клиентский Initial не короче 1200 байт (RFC 9000 §14.1)
)

// OpenerOptions — режим Opener и форма приманки. Нули в Count, Length и TTL — поведение движка по умолчанию (одна датаграмма,
// 1200 байт у v2, обычный TTL).
type OpenerOptions struct {
	Mode   string // off | auto | on | auto_v2 | on_v2
	Count  int    // сколько приманок слать перед рукопожатием (quic.decoy_count)
	Length int    // длина приманки v2 в байтах (quic.decoy_length); у decoy_first_byte приманка всегда один байт, поле игнорируется
	TTL    int    // TTL приманок (quic.decoy_ttl): небольшое значение истекает по дороге — наблюдатель видит приманку, сервер нет
}

func (o OpenerOptions) v2() bool { return o.Mode == OpenerAutoV2 || o.Mode == OpenerOnV2 }

func (o OpenerOptions) initial() bool { return o.Mode == OpenerAutoInit || o.Mode == OpenerOnInit }

// HasLength: режим, у которого приманка имеет длину (v2 и настоящий Initial).
func (o OpenerOptions) HasLength() bool { return o.v2() || o.initial() }

// OpenerLXBlock возвращает значение корневого ключа lx конфига движка для режима mode, либо nil (off и незнакомое значение).
func OpenerLXBlock(mode string) map[string]any { return OpenerLXBlockOpts(OpenerOptions{Mode: mode}) }

// OpenerLXBlockOpts — OpenerLXBlock с формой приманки. Значения вне пределов отбрасываются (движок отверг бы весь конфиг), длина у не-v2
// режимов тоже: проверку значений делает настройка (core), здесь конфиг должен остаться собираемым при любой записи в базе.
func OpenerLXBlockOpts(o OpenerOptions) map[string]any {
	quic := map[string]any{"method": "decoy_first_byte"}
	if o.v2() {
		quic["method"] = "decoy_quic_v2"
	}
	if o.initial() {
		quic["method"] = "decoy_quic_initial"
	}
	switch o.Mode {
	case OpenerAuto, OpenerAutoV2, OpenerAutoInit:
	case OpenerOn, OpenerOnV2, OpenerOnInit:
		// прямой путь сразу «подозрительный» (приманка с первой попытки); остальные пути (через цепочку) по умолчанию тоже подозрительные
		quic["detour_type"] = map[string]any{"direct": "suspect"}
	default:
		return nil
	}
	if o.Count >= 1 && o.Count <= OpenerMaxCount {
		quic["decoy_count"] = o.Count
	}
	minLen := OpenerMinLen
	if o.initial() {
		minLen = OpenerMinInit
	}
	if o.HasLength() && o.Length >= minLen && o.Length <= OpenerMaxLen {
		quic["decoy_length"] = o.Length
	}
	if o.TTL >= 1 && o.TTL <= 255 {
		quic["decoy_ttl"] = o.TTL
	}
	return map[string]any{"sniff_guard": map[string]any{
		// фильтр типов: узлы конфига на старте (direct, switch, WARP) не охраняются; остальные узлы регистрирует registerOpenerNode
		"nodes": map[string]any{"outbound_type": openerTypes},
		"quic":  quic,
	}}
}

// nodeRegistrar — то, что добавляет патч движка 0013 к охраннику.
type nodeRegistrar interface {
	RegisterNode(tag string, info lxsniffguard.NodeInfo)
	UnregisterNode(tag string)
}

func (e *Engine) openerRegistrar() nodeRegistrar {
	g := lxsniffguard.FromContext(e.ctx)
	if g == nil {
		return nil
	}
	r, _ := any(g).(nodeRegistrar)
	return r
}

// OpenerActive: движок запущен с lx.sniff_guard и умеет охранять узлы, созданные после запуска.
func (e *Engine) OpenerActive() bool { return e.openerRegistrar() != nil }

// OpenerGuardPresent: в конфиге движка есть охранник (lx.sniff_guard), независимо от патча.
func (e *Engine) OpenerGuardPresent() bool { return lxsniffguard.FromContext(e.ctx) != nil }

// openerCovers: охраняется ли узел с таким JSON.
func openerCovers(raw []byte) bool {
	var head struct {
		Type string `json:"type"`
		Obfs *struct {
			Type string `json:"type"`
		} `json:"obfs"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return false
	}
	for _, t := range openerTypes {
		if head.Type == t {
			return !(t == "hysteria2" && head.Obfs != nil && head.Obfs.Type == "salamander")
		}
	}
	return false
}

// registerOpenerNode регистрирует узел tag в охраннике перед созданием; возвращает функцию отмены регистрации (nil — не регистрировали).
// SNIMismatch=true: у узлов Brod SNI обычно чужое, и охраннику разрешено двигать метку пути по итогам попыток.
func (e *Engine) registerOpenerNode(tag string, raw []byte) (unregister func()) {
	r := e.openerRegistrar()
	if r == nil || tag == "" || !openerCovers(raw) {
		return nil
	}
	var head struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(raw, &head)
	r.RegisterNode(tag, lxsniffguard.NodeInfo{Type: head.Type, SNIMismatch: true})
	return func() { r.UnregisterNode(tag) }
}

// OpenerCoversNode: охраняется ли узел с таким JSON (hysteria2 без Salamander, tuic) — для него Opener что-то меняет.
func OpenerCoversNode(raw []byte) bool { return openerCovers(raw) }
