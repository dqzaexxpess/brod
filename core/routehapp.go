package core

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"brod/rulesets"
)

// Профиль маршрутизации в формате Happ (его же присылают панели подписок: Remnawave, Marzban и др.). Ссылка happ://routing/onadd/<base64>
// (или .../add/...) либо сам JSON с полями DirectSites, DirectIp, ProxySites, ProxyIp, BlockSites, BlockIp, RouteOrder, Name. Значения —
// в записи xray: domain:, full:, keyword:, regexp:, geosite:, geoip:, подсети. Переносится только то, что однозначно ложится на правила Brod;
// остальное (неизвестные geosite/geoip, ext:, DNS-настройки, GlobalProxy) пропускается, и список пропущенного показывается пользователю.

var happKeys = []string{"directsites", "directip", "proxysites", "proxyip", "blocksites", "blockip", "routeorder", "globalproxy"}

// happRouting сообщает, что text — профиль Happ, и возвращает JSON (для ссылки — декодированный из base64; битую base64 отдаёт как есть,
// разбор тогда вернёт «повреждён»).
func happRouting(text string) ([]byte, bool) {
	t := strings.TrimSpace(text)
	if len(t) >= len("happ://routing/") && strings.EqualFold(t[:len("happ://routing/")], "happ://routing/") {
		rest := t[len("happ://routing/"):]
		for _, p := range []string{"onadd/", "add/"} {
			if len(rest) >= len(p) && strings.EqualFold(rest[:len(p)], p) {
				rest = rest[len(p):]
				break
			}
		}
		rest = strings.TrimRight(strings.TrimSpace(rest), "/")
		if u, err := url.PathUnescape(rest); err == nil {
			rest = u
		}
		rest = strings.Map(func(r rune) rune {
			if r == '\n' || r == '\r' || r == ' ' {
				return -1
			}
			return r
		}, rest)
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if b, err := enc.DecodeString(rest); err == nil {
				return b, true
			}
		}
		return []byte(rest), true
	}
	if strings.HasPrefix(t, "{") {
		var m map[string]json.RawMessage
		if json.Unmarshal([]byte(t), &m) != nil {
			return nil, false
		}
		hasRules, hasHapp := false, false
		for k := range m {
			lk := strings.ToLower(k)
			if lk == "rules" {
				hasRules = true
			}
			for _, h := range happKeys {
				if lk == h {
					hasHapp = true
				}
			}
		}
		if hasHapp && !hasRules {
			return []byte(t), true
		}
	}
	return nil, false
}

func happStrings(m map[string]any, key string) ([]string, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	switch x := v.(type) {
	case string:
		var out []string
		for _, p := range strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == '\n' }) {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out, nil
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("поле %s: ожидался список строк", key)
			}
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("поле %s: ожидался список строк", key)
}

// happBucket — условия одного действия, разложенные по видам (виды внутри правила складываются по «И», поэтому каждый вид — своё правило).
type happBucket struct {
	suffix, full, keyword, regex, geosite, geoip, cidr []string
	private                                            bool
}

var happRe = regexp.MustCompile(`^[a-z0-9._-]+$`)

// matchesAllRegex: регулярное выражение совпадает с любым из типичных имён, то есть с «всем трафиком» (так на чужом профиле не провести всё в обход).
func matchesAllRegex(expr string) bool {
	re, err := regexp.Compile(expr)
	if err != nil {
		return false
	}
	for _, d := range []string{"example.com", "www.google.com", "a.b.c.d.example.net", "xn--probe.invalid", "localhost"} {
		if !re.MatchString(d) {
			return false
		}
	}
	return true
}

// tooBroadPrefix: подсеть шире /8 (IPv4) или /16 (IPv6) — те же пределы, что у проверки встроенных списков.
func tooBroadPrefix(p netip.Prefix) bool {
	if p.Addr().Is4() {
		return p.Bits() < 8
	}
	return p.Bits() < 16
}

func (b *happBucket) add(v string, notes *[]string) {
	low := strings.ToLower(v)
	switch {
	case strings.HasPrefix(low, "domain:"):
		b.suffix = append(b.suffix, strings.TrimSpace(v[7:]))
	case strings.HasPrefix(low, "full:"):
		b.full = append(b.full, strings.TrimSpace(v[5:]))
	case strings.HasPrefix(low, "keyword:"):
		b.keyword = append(b.keyword, strings.ToLower(strings.TrimSpace(v[8:])))
	case strings.HasPrefix(low, "regexp:"):
		expr := strings.TrimSpace(v[7:])
		if matchesAllRegex(expr) {
			*notes = append(*notes, "пропущено слишком широкое регулярное выражение «"+truncate(expr, 40)+"» (совпадает со всем)")
			return
		}
		b.regex = append(b.regex, expr)
	case strings.HasPrefix(low, "geosite:"):
		name := "geosite-" + strings.TrimPrefix(low, "geosite:")
		if hasBuiltinSet(name) {
			b.geosite = append(b.geosite, name)
		} else {
			*notes = append(*notes, "нет встроенного списка для "+truncate(v, 60))
		}
	case low == "geoip:private":
		b.private = true
	case strings.HasPrefix(low, "geoip:"):
		name := "geoip-" + strings.TrimPrefix(low, "geoip:")
		if hasBuiltinSet(name) {
			b.geoip = append(b.geoip, name)
		} else {
			*notes = append(*notes, "нет встроенного списка для "+truncate(v, 60))
		}
	case strings.HasPrefix(low, "ext:") || strings.HasPrefix(low, "ext-"):
		*notes = append(*notes, "внешний файл не поддерживается: "+truncate(v, 60))
	default:
		if p, err := netip.ParsePrefix(v); err == nil {
			if tooBroadPrefix(p) {
				*notes = append(*notes, "пропущена слишком широкая подсеть "+v)
				return
			}
			b.cidr = append(b.cidr, v)
		} else if _, err := netip.ParseAddr(v); err == nil {
			b.cidr = append(b.cidr, v)
		} else if happRe.MatchString(low) && strings.Contains(low, ".") {
			b.suffix = append(b.suffix, low) // голое имя в xray — подстрока; берём домен с поддоменами (уже, без случайных совпадений)
		} else if happRe.MatchString(low) {
			b.keyword = append(b.keyword, low)
		} else {
			*notes = append(*notes, "не распознано: "+truncate(v, 60))
		}
	}
}

func hasBuiltinSet(name string) bool {
	for _, s := range rulesets.Sets {
		if s.Name == name {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func chunk(in []string, n int) [][]string {
	var out [][]string
	for len(in) > n {
		out = append(out, in[:n])
		in = in[n:]
	}
	if len(in) > 0 {
		out = append(out, in)
	}
	return out
}

func (b *happBucket) rules(action, label string) []RouteRule {
	var out []RouteRule
	emit := func(kind string, m RouteMatch) {
		out = append(out, RouteRule{Title: label + ": " + kind, Enabled: true, Action: action, Match: m})
	}
	for _, c := range chunk(b.suffix, maxListItems) {
		emit("домены с поддоменами", RouteMatch{DomainSuffix: c})
	}
	for _, c := range chunk(b.full, maxListItems) {
		emit("точные домены", RouteMatch{Domain: c})
	}
	for _, c := range chunk(b.keyword, maxListItems) {
		emit("ключевые слова", RouteMatch{DomainKeyword: c})
	}
	for _, c := range chunk(b.regex, maxListItems) {
		emit("регулярные выражения", RouteMatch{DomainRegex: c})
	}
	for _, c := range chunk(b.geosite, maxListItems) {
		emit("списки доменов", RouteMatch{RuleSet: c})
	}
	for _, c := range chunk(b.geoip, maxListItems) {
		emit("списки адресов", RouteMatch{RuleSet: c})
	}
	for _, c := range chunk(b.cidr, maxListItems) {
		emit("подсети", RouteMatch{IPCIDR: c})
	}
	if b.private {
		emit("частные адреса", RouteMatch{IPIsPrivate: true})
	}
	return out
}

// happToProfile переводит профиль Happ в правила Brod (без проверки: её делает parseProfileText тем же валидатором, что и для ручного ввода).
func happToProfile(raw []byte) (shareDoc, []string, error) {
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil {
		return shareDoc{}, nil, fmt.Errorf("повреждён (%v)", err)
	}
	m := map[string]any{}
	for k, v := range in {
		m[strings.ToLower(k)] = v
	}
	var notes []string
	buckets := map[string]*happBucket{"block": {}, "proxy": {}, "direct": {}}
	for _, f := range []struct{ key, action string }{
		{"blocksites", "block"}, {"blockip", "block"}, {"proxysites", "proxy"}, {"proxyip", "proxy"}, {"directsites", "direct"}, {"directip", "direct"},
	} {
		list, err := happStrings(m, f.key)
		if err != nil {
			return shareDoc{}, nil, err
		}
		if len(list) > 5*maxListItems {
			return shareDoc{}, nil, fmt.Errorf("поле %s: слишком много записей", f.key)
		}
		for _, v := range list {
			buckets[f.action].add(v, &notes)
		}
	}
	order := []string{"block", "proxy", "direct"} // порядок Happ по умолчанию: block-proxy-direct
	if s, _ := m["routeorder"].(string); s != "" {
		var o []string
		seen := map[string]bool{}
		for _, p := range strings.Split(strings.ToLower(s), "-") {
			if buckets[p] != nil && !seen[p] {
				o = append(o, p)
				seen[p] = true
			}
		}
		for _, p := range order {
			if !seen[p] {
				o = append(o, p)
			}
		}
		order = o
	}
	labels := map[string]string{"block": "Блокировка", "proxy": "Через VPN", "direct": "Напрямую"}
	doc := shareDoc{V: 1}
	if n, ok := m["name"].(string); ok {
		doc.Name = truncate(cleanOneLine(n), maxProfileName)
	}
	for _, a := range order {
		doc.Rules = append(doc.Rules, buckets[a].rules(a, labels[a])...)
	}
	if g, ok := m["globalproxy"]; ok && fmt.Sprint(g) == "true" {
		notes = append(notes, "GlobalProxy: у Brod общий режим задаётся в настройках, а не профилем")
	}
	if len(notes) > 30 {
		notes = append(notes[:30], fmt.Sprintf("… и ещё %d", len(notes)-30))
	}
	return doc, notes, nil
}

// cleanOneLine убирает управляющие символы из чужого названия.
func cleanOneLine(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0x20 && r != 0x7f {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}
