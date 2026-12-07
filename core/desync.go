package core

import (
	"fmt"
	"regexp"
	"runtime"
	"strings"
)

// Движок desync (ишью #2, патч движка patches/lx/0015-desync-engine.patch): поле правила "desync" заменяет tls_fragment, tls_record_fragment и
// tls_spoof одной настраиваемой схемой: первый TLS-пакет режется в заданных точках, при необходимости уходит не по порядку и/или после ложного,
// которого сервер не принимает. Профили (desync.profile):
//
//	off    — не применять (поле можно оставить в правиле, оно игнорируется);
//	auto   — набор подберёт Brod: пока это первый кандидат платформы (DesyncCandidates), позже сюда встанет автоподбор под провайдера;
//	         с непустым preset — именно этот пресет;
//	custom — поля ниже заданы вручную.
//
// Поля custom совпадают с объектом "desync" движка (option/desync.go в патче): split, disorder, fooling, fake_ttl, fake_sni, pause_min_ms, pause_max_ms.
const (
	DesyncOff    = "off"
	DesyncAuto   = "auto"
	DesyncCustom = "custom"
)

// DesyncRule — настройки desync в правиле.
type DesyncRule struct {
	Profile    string   `json:"profile"`                // off | auto | custom
	Preset     string   `json:"preset,omitempty"`       // только при auto: имя пресета из DesyncCandidates; пусто — первый кандидат платформы
	Split      []string `json:"split,omitempty"`        // точки разреза: число (байт от начала записи TLS) или sni_start, sni_mid, midsld, sni_end, sni_ext, ext_start с поправкой (midsld+1)
	Disorder   bool     `json:"disorder,omitempty"`     // первый кусок с коротким TTL, ядро досылает его позже: сервер получает куски не по порядку
	Fooling    string   `json:"fooling,omitempty"`      // ttl (Linux и Android без root) | md5sig (Linux; на Android зависит от ядра и там не предлагается) | badsum | badseq (сырые сокеты); пусто — без ложного пакета
	FakeTTL    int      `json:"fake_ttl,omitempty"`     // TTL ложного пакета и первого куска disorder; 0 — по умолчанию движка (4)
	FakeSNI    string   `json:"fake_sni,omitempty"`     // имя в ложном пакете; пусто — www.google.com
	FakeMods   []string `json:"fake_mods,omitempty"`    // rnd (случайные random и session id в ложном пакете) | rndsni (случайное имя вместо fake_sni); только вместе с ложным пакетом
	OOB        bool     `json:"oob,omitempty"`          // один срочный байт (MSG_OOB) после первого куска: сервер его отбрасывает, DPI видит лишний байт в ClientHello; Linux и Android
	PauseMinMS int      `json:"pause_min_ms,omitempty"` // пауза между кусками, мс; только минимум — фиксированная пауза
	PauseMaxMS int      `json:"pause_max_ms,omitempty"`
}

// DesyncPreset — готовый набор для автоподбора: имя, описание и поля движка.
type DesyncPreset struct {
	Name  string
	Title string
	Rule  DesyncRule // Profile = custom: поля как для ручной настройки
	// Platforms — GOOS, где пресет предлагается (кандидат подбора); пусто — везде. Первый кандидат платформы (его берёт auto без пресета) на
	// Android безобидный (разрез), ложный пакет там только пробуется подбором: на устройстве он не проверен, а если способ недоступен,
	// движок пропускает ложный пакет и только режет.
	Platforms []string
}

// desyncPresets — порядок важен: DesyncCandidates отдаёт его как порядок перебора (от самого безобидного и дешёвого к тяжёлому).
var desyncPresets = []DesyncPreset{
	{Name: "split-sni", Title: "Разрез ClientHello на имени сайта", Rule: DesyncRule{Profile: DesyncCustom, Split: []string{"2", "sni_mid"}}},
	{Name: "disorder-midsld", Title: "Первый кусок позже второго (разрез в середине домена второго уровня)", Rule: DesyncRule{Profile: DesyncCustom, Split: []string{"midsld"}, Disorder: true, FakeTTL: 4}},
	{Name: "fake-ttl", Title: "Ложный ClientHello с коротким TTL, затем разрез", Rule: DesyncRule{Profile: DesyncCustom, Split: []string{"sni_end", "sni_end+3"}, Fooling: "ttl", FakeTTL: 4, FakeSNI: "www.google.com"}, Platforms: []string{"linux", "android"}},
	{Name: "fake-ttl-rnd", Title: "Ложный ClientHello со случайными полями и именем, TTL 4, затем разрез", Rule: DesyncRule{Profile: DesyncCustom, Split: []string{"sni_end", "sni_end+3"}, Fooling: "ttl", FakeTTL: 4, FakeMods: []string{"rnd", "rndsni"}}, Platforms: []string{"linux", "android"}},
	{Name: "fake-md5sig", Title: "Ложный ClientHello с подписью TCP-MD5, затем разрез", Rule: DesyncRule{Profile: DesyncCustom, Split: []string{"sni_end", "sni_end+3"}, Fooling: "md5sig", FakeSNI: "www.google.com"}, Platforms: []string{"linux"}},
	// срочный байт опаснее остальных (сервер, читающий его в поток, оборвёт соединение): последний в переборе, по умолчанию не выбирается
	{Name: "oob-sni", Title: "Срочный байт после первого куска, разрез в имени сайта", Rule: DesyncRule{Profile: DesyncCustom, Split: []string{"3", "sni_mid"}, OOB: true}, Platforms: []string{"linux", "android"}},
}

// DesyncCandidates — пресеты, которые имеет смысл пробовать на платформе goos, в порядке перебора. Для автоподбора (отдельная фича): он
// пройдёт по списку, замерит доступность целевых доменов и запомнит победителя для сети.
func DesyncCandidates(goos string) []DesyncPreset {
	var out []DesyncPreset
	for _, p := range desyncPresets {
		if len(p.Platforms) == 0 || containsString(p.Platforms, goos) {
			out = append(out, p)
		}
	}
	return out
}

func desyncPresetByName(name string) (DesyncPreset, bool) {
	for _, p := range desyncPresets {
		if p.Name == name {
			return p, true
		}
	}
	return DesyncPreset{}, false
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var (
	desyncPointRe  = regexp.MustCompile(`^([1-9][0-9]{0,4}|(sni_start|sni_mid|sni_end|midsld|sni_ext|ext_start)([+-][0-9]{1,4})?)$`)
	desyncFoolings = map[string]bool{"ttl": true, "md5sig": true, "badsum": true, "badseq": true}
	desyncFakeMods = map[string]bool{"rnd": true, "rndsni": true}
)

const (
	maxDesyncPoints  = 16
	maxDesyncPauseMS = 5000
)

// validate проверяет поле как ручные настройки; сообщения по-русски, значения те же, что проверяет движок при загрузке конфига.
func (d *DesyncRule) validate(goos string) error {
	switch d.Profile {
	case DesyncOff:
		return nil
	case DesyncAuto:
		if d.Preset != "" {
			p, ok := desyncPresetByName(d.Preset)
			if !ok {
				return fmt.Errorf("desync: нет пресета %q", d.Preset)
			}
			if len(p.Platforms) > 0 && !containsString(p.Platforms, goos) {
				return fmt.Errorf("desync: пресет %q недоступен на этой платформе", d.Preset)
			}
		}
		if d.hasCustomFields() {
			return fmt.Errorf("desync: при профиле auto поля вручную не задаются (нужен профиль custom)")
		}
		return nil
	case DesyncCustom:
		if d.Preset != "" {
			return fmt.Errorf("desync: пресет задаётся только при профиле auto")
		}
	default:
		return fmt.Errorf("desync: профиль %q: нужен off, auto или custom", d.Profile)
	}
	if !d.hasCustomFields() {
		return fmt.Errorf("desync: при профиле custom нужно задать хотя бы разрез, disorder или ложный пакет")
	}
	if len(d.Split) > maxDesyncPoints {
		return fmt.Errorf("desync: точек разреза не больше %d", maxDesyncPoints)
	}
	for i, s := range d.Split {
		d.Split[i] = strings.ToLower(strings.TrimSpace(s))
		if !desyncPointRe.MatchString(d.Split[i]) {
			return fmt.Errorf("desync: точка разреза %q: нужно число байт (1–65535) или sni_start, sni_mid, midsld, sni_end, sni_ext, ext_start с поправкой вида +1", s)
		}
	}
	if d.Fooling != "" && !desyncFoolings[d.Fooling] {
		return fmt.Errorf("desync: способ ложного пакета %q: нужен ttl, md5sig, badsum или badseq", d.Fooling)
	}
	if d.FakeTTL < 0 || d.FakeTTL > 255 {
		return fmt.Errorf("desync: TTL ложного пакета от 1 до 255")
	}
	if d.FakeTTL != 0 && d.Fooling == "" && !d.Disorder {
		return fmt.Errorf("desync: TTL нужен только вместе с ложным пакетом или disorder")
	}
	if d.FakeSNI != "" {
		if d.Fooling == "" {
			return fmt.Errorf("desync: имя в ложном пакете задаётся только вместе со способом ложного пакета")
		}
		d.FakeSNI = strings.ToLower(strings.TrimSpace(d.FakeSNI))
		if !spoofHostRe.MatchString(d.FakeSNI) || len(d.FakeSNI) > 253 {
			return fmt.Errorf("desync: имя в ложном пакете: нужно имя сайта вроде www.example.com")
		}
	}
	if len(d.FakeMods) > 0 {
		if d.Fooling == "" {
			return fmt.Errorf("desync: изменения ложного пакета (fake_mods) задаются только вместе со способом ложного пакета")
		}
		seen := map[string]bool{}
		for i, m := range d.FakeMods {
			m = strings.ToLower(strings.TrimSpace(m))
			d.FakeMods[i] = m
			if !desyncFakeMods[m] {
				return fmt.Errorf("desync: изменение ложного пакета %q: нужно rnd или rndsni", m)
			}
			if seen[m] {
				return fmt.Errorf("desync: изменение ложного пакета %q указано дважды", m)
			}
			seen[m] = true
		}
		if seen["rndsni"] && d.FakeSNI != "" {
			return fmt.Errorf("desync: rndsni заменяет имя в ложном пакете: задайте что-то одно")
		}
	}
	if d.OOB && goos != "linux" && goos != "android" {
		return fmt.Errorf("desync: срочный байт (oob) работает только на Linux и Android")
	}
	if d.PauseMinMS < 0 || d.PauseMaxMS < 0 || d.PauseMinMS > maxDesyncPauseMS || d.PauseMaxMS > maxDesyncPauseMS {
		return fmt.Errorf("desync: пауза от 0 до %d мс", maxDesyncPauseMS)
	}
	if d.PauseMaxMS != 0 && d.PauseMaxMS < d.PauseMinMS {
		return fmt.Errorf("desync: верхняя граница паузы (%d) меньше нижней (%d)", d.PauseMaxMS, d.PauseMinMS)
	}
	return nil
}

func (d *DesyncRule) hasCustomFields() bool {
	return len(d.Split) > 0 || d.Disorder || d.Fooling != "" || d.FakeTTL != 0 || d.FakeSNI != "" || len(d.FakeMods) > 0 || d.OOB || d.PauseMinMS != 0 || d.PauseMaxMS != 0
}

// resolved возвращает набор полей, который уйдёт в движок: для auto — пресет (заданный или первый кандидат платформы), для custom — сами поля;
// nil — применять нечего (off, нет поля, нет кандидатов).
func (d *DesyncRule) resolved(goos string) *DesyncRule {
	if d == nil {
		return nil
	}
	switch d.Profile {
	case DesyncCustom:
		return d
	case DesyncAuto:
		if d.Preset != "" {
			if p, ok := desyncPresetByName(d.Preset); ok {
				r := p.Rule
				return &r
			}
			return nil
		}
		if c := DesyncCandidates(goos); len(c) > 0 {
			r := c[0].Rule
			return &r
		}
	}
	return nil
}

// engineObject — объект "desync" для правила route-options движка; nil, если применять нечего.
func (d *DesyncRule) engineObject(goos string) map[string]any {
	r := d.resolved(goos)
	if r == nil {
		return nil
	}
	o := map[string]any{}
	if len(r.Split) > 0 {
		o["split"] = r.Split
	}
	if r.Disorder {
		o["disorder"] = true
	}
	if r.Fooling != "" {
		o["fooling"] = r.Fooling
	}
	if r.FakeTTL != 0 {
		o["fake_ttl"] = r.FakeTTL
	}
	if r.FakeSNI != "" {
		o["fake_sni"] = r.FakeSNI
	}
	if len(r.FakeMods) > 0 {
		o["fake_mods"] = r.FakeMods
	}
	if r.OOB {
		o["oob"] = true
	}
	if r.PauseMinMS != 0 {
		o["pause_min_ms"] = r.PauseMinMS
	}
	if r.PauseMaxMS != 0 {
		o["pause_max_ms"] = r.PauseMaxMS
	}
	return o
}

// validateDesync вызывается из RouteRule.validate: desync только для direct и несовместим со старыми приёмами (движок отвергает такой конфиг).
func (r *RouteRule) validateDesync() error {
	if r.Desync == nil {
		return nil
	}
	if err := r.Desync.validate(runtime.GOOS); err != nil {
		return err
	}
	if r.Desync.Profile == DesyncOff {
		return nil
	}
	if r.Action != ActionDirect {
		// движок режет первый пакет соединения правила: при proxy это ClientHello внутри туннеля, его DPI провайдера не видит, толку нет
		return fmt.Errorf("desync задаётся только для действия direct (при proxy и block его некуда применить: ClientHello идёт внутри туннеля или не уходит)")
	}
	if r.TLSFragment || r.TLSRecordFragment || r.TLSSpoof != "" {
		return fmt.Errorf("desync заменяет дробление TLS и подмену SNI: включите либо desync, либо их (поля tls_fragment, tls_record_fragment, tls_spoof)")
	}
	return nil
}
