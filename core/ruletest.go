package core

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	C "github.com/sagernet/sing-box/constant"

	"brod/engine"
	"brod/store"
)

// «Проверить правило»: что произойдёт с трафиком к домену, адресу или от процесса, без настоящего соединения и без DNS.
//
// Сопоставление не дублируется: запрос прогоняется по той же таблице маршрута, которую собирает applyTUN, тем же Match, что и боевое
// соединение (engine.MatchRoute). Если VPN включён, берётся таблица работающего движка; если выключен, на время проверки собирается
// такая же таблица во временном движке без входов (он ничего не слушает и не трогает сеть), из сохранённых правил.

// RuleTestReq — запрос проверки. Достаточно Target; остальное уточняет условия, которых по одному имени не знаешь.
type RuleTestReq struct {
	Target  string `json:"target"`            // домен, IP или имя процесса; «host:порт» задаёт и порт
	Kind    string `json:"kind,omitempty"`    // domain | ip | process; пусто — определить по виду Target
	Port    int    `json:"port,omitempty"`    // порт назначения
	Network string `json:"network,omitempty"` // tcp | udp; пусто — tcp (правила по сети помечаются как зависящие)
	Process string `json:"process,omitempty"` // имя процесса (или полный путь), чей трафик проверяем
}

// RuleTestDep — правило выше сработавшего (или любое, если не сработало ни одно), условия которого по запросу определить нельзя.
type RuleTestDep struct {
	No    int      `json:"no"` // номер правила в списке (с 1)
	ID    string   `json:"id"`
	Title string   `json:"title,omitempty"`
	Needs []string `json:"needs"` // чего не хватает: port, network, process, source, protocol, wifi, address, name
}

// RuleTestResult — ответ проверки.
type RuleTestResult struct {
	Kind    string `json:"kind"` // domain | ip | process
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	Network string `json:"network"`
	Process string `json:"process,omitempty"`
	Engine  string `json:"engine"` // live — таблица работающего движка; temp — временная из сохранённых правил (VPN выключен)

	Layer     string `json:"layer"` // user — правило пользователя; builtin — встроенное правило, список или режим; final — ничего не подошло, итог режима
	RuleNo    int    `json:"rule_no,omitempty"`
	RuleID    string `json:"rule_id,omitempty"`
	RuleTitle string `json:"rule_title,omitempty"`
	RuleText  string `json:"rule_text,omitempty"` // описание правила от движка (условия)
	Action    string `json:"action"`              // proxy | direct | block
	Exit      string `json:"exit"`                // active | node | warp | target | direct | block
	ExitLabel string `json:"exit_label"`          // понятная подпись выхода
	Note      string `json:"note,omitempty"`

	Depends []RuleTestDep `json:"depends,omitempty"`
}

var ruleTestMu sync.Mutex // временный движок тяжёлый: проверки идут по одной

// parseRuleTestTarget определяет вид и разбирает порт из «host:port».
func parseRuleTestTarget(req RuleTestReq) (kind, host string, port int, process string, err error) {
	t := strings.TrimSpace(req.Target)
	process = strings.TrimSpace(req.Process)
	port = req.Port
	if t == "" && process == "" {
		return "", "", 0, "", fmt.Errorf("%w: пустой запрос: укажите домен, IP или имя процесса", ErrInvalid)
	}
	if t == "" {
		return "process", "", port, process, nil
	}
	kind = req.Kind
	switch kind {
	case "", "domain", "ip", "process":
	default:
		return "", "", 0, "", fmt.Errorf("%w: вид %q: нужно domain, ip или process", ErrInvalid, kind)
	}
	if kind == "process" {
		return "process", "", port, t, nil
	}
	h := t
	if hh, p, e := net.SplitHostPort(t); e == nil {
		if n, e := strconv.Atoi(p); e == nil && n > 0 && n < 65536 {
			h, port = strings.Trim(hh, "[]"), n
		}
	}
	h = strings.Trim(h, "[]")
	if a, e := netip.ParseAddr(h); e == nil {
		return "ip", a.Unmap().String(), port, process, nil
	}
	if kind == "ip" {
		return "", "", 0, "", fmt.Errorf("%w: %q не IP-адрес", ErrInvalid, t)
	}
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	looksProcess := strings.ContainsAny(h, `/\`) || strings.HasSuffix(h, ".exe") || !strings.Contains(h, ".")
	if kind == "" && looksProcess {
		return "process", "", port, t, nil
	}
	if d, e := domainOf(h); e != nil || h == "" {
		return "", "", 0, "", fmt.Errorf("%w: %q не домен", ErrInvalid, t)
	} else {
		h = d
	}
	return "domain", h, port, process, nil
}

// RuleTest отвечает, какое правило и какой выход сработают для запроса.
func (c *Core) RuleTest(req RuleTestReq) (RuleTestResult, error) {
	kind, host, port, process, err := parseRuleTestTarget(req)
	if err != nil {
		return RuleTestResult{}, err
	}
	nw := strings.ToLower(strings.TrimSpace(req.Network))
	netGiven := nw != ""
	switch nw {
	case "":
		nw = "tcp"
	case "tcp", "udp":
	default:
		return RuleTestResult{}, fmt.Errorf("%w: сеть %q: нужно tcp или udp", ErrInvalid, req.Network)
	}
	if port < 0 || port > 65535 {
		return RuleTestResult{}, fmt.Errorf("%w: порт вне диапазона", ErrInvalid)
	}

	ruleTestMu.Lock()
	defer ruleTestMu.Unlock()
	eng, tmap, rules, kindEng, done, err := c.ruleTestEngine()
	if err != nil {
		return RuleTestResult{}, err
	}
	defer done()

	q := engine.RouteQuery{Inbound: InboundTUN, Domain: "", Port: uint16(port), Network: nw}
	switch kind {
	case "domain":
		q.Domain = host
	case "ip":
		q.Addr = netip.MustParseAddr(host)
	}
	procPath := ""
	if process != "" {
		procPath = process
		if !strings.ContainsAny(process, `/\`) {
			procPath = "/" + process
		}
		q.ProcessPath = procPath
	}
	hit := eng.MatchRoute(q)

	res := RuleTestResult{Kind: kind, Host: host, Port: port, Network: nw, Process: process, Engine: kindEng, RuleText: hit.Rule}
	pathGiven := strings.ContainsAny(process, `/\`)
	have := ruleTestHave{port: port != 0, network: netGiven, process: process != "", path: pathGiven, ip: kind != "domain", name: kind != "ip"}

	userEnd := len(rules)
	hitUser := -1
	if id, ok := tmap.ruleID(hit.Index); ok && hit.Index >= 0 {
		for i, r := range rules {
			if r.ID == id {
				hitUser = i
				break
			}
		}
	}
	if hitUser >= 0 {
		userEnd = hitUser
	}
	for i := 0; i < userEnd; i++ {
		r := rules[i]
		if !r.Enabled || (len(r.Match.RuleSet) > 0 && r.refsMissingSet(c.ruleTestUserSets())) {
			continue
		}
		if needs := r.Match.unknownFor(have); len(needs) > 0 {
			res.Depends = append(res.Depends, RuleTestDep{No: i + 1, ID: r.ID, Title: r.Title, Needs: needs})
		}
	}
	if len(res.Depends) > 8 {
		res.Depends = res.Depends[:8]
	}

	if kind == "process" {
		res.Note = "Проверка по процессу без адреса назначения: сработают только правила, у которых нет условий по домену и адресу."
	} else if kind == "domain" {
		res.Note = "Имя не резолвится: правила по IP-адресу назначения для этого запроса не проверялись (см. список зависящих правил)."
	}
	outbound := hit.Outbound
	switch {
	case hitUser >= 0:
		r := rules[hitUser]
		res.Layer, res.RuleNo, res.RuleID, res.RuleTitle = "user", hitUser+1, r.ID, r.Title
		res.Action = r.Action
	case hit.Index < 0:
		res.Layer = "final"
		outbound = OutApp
		if c.cfg.TUN.Mode == ModeBlocked || c.cfg.TUN.Mode == "" {
			outbound = OutAppTUN
		}
	default:
		res.Layer = "builtin"
	}
	if hit.Action == C.RuleActionTypeReject || (hitUser >= 0 && res.Action == ActionBlock) {
		res.Action, res.Exit, res.ExitLabel = ActionBlock, "block", "блокируется"
		if hit.Method == "drop" {
			res.ExitLabel = "блокируется (молча отбрасывается)"
		}
		return res, nil
	}
	if hit.Action == C.RuleActionTypeHijackDNS {
		res.Action, res.Exit, res.ExitLabel = ActionDirect, "direct", "DNS-запрос: отвечает демон"
		return res, nil
	}
	c.ruleTestExit(&res, outbound, host, rules, hitUser)
	return res, nil
}

// ruleTestExit заполняет действие и выход по тегу выхода в таблице движка.
func (c *Core) ruleTestExit(res *RuleTestResult, outbound, host string, rules []RouteRule, hitUser int) {
	if strings.HasPrefix(outbound, "rt-") && hitUser >= 0 {
		res.Action = ActionProxy
		for _, s := range c.RouteViaStates() {
			if s.Rule != rules[hitUser].ID {
				continue
			}
			suffix := ""
			if s.Fallback {
				suffix = " (запасной вариант: подходящего выхода нет)"
			}
			switch s.Target {
			case "node":
				res.Exit, res.ExitLabel = "node", c.nodeLabel(s.Node)+suffix
			case "warp":
				res.Exit, res.ExitLabel = "warp", "WARP"+suffix
			case "active":
				res.Exit, res.ExitLabel = "active", c.activeLabel()+suffix
			case "direct":
				res.Exit, res.ExitLabel = "direct", "напрямую"+suffix
			default:
				res.Action, res.Exit, res.ExitLabel = ActionBlock, "block", "соединения отклоняются: нет подходящего выхода"
			}
			return
		}
		v := rules[hitUser].Via
		res.Exit = "node"
		res.ExitLabel = "выход правила: " + viaText(v) + " (привяжется при включённом VPN)"
		return
	}
	route, name, label := c.routeOf(outbound, host)
	switch route {
	case RouteDirect:
		res.Action, res.Exit = ActionDirect, "direct"
	case RouteTarget:
		res.Action, res.Exit = ActionProxy, "target"
		label += " (по домену)"
		_ = name
	default:
		res.Action, res.Exit = ActionProxy, "active"
		if label == "WARP" {
			res.Exit = "warp"
		}
	}
	res.ExitLabel = label
}

func viaText(v *RouteVia) string {
	switch {
	case v == nil:
		return "общий"
	case v.Kind == ViaCountry:
		return "страна " + v.Country
	case v.Kind == ViaWarp:
		return "WARP"
	default:
		return "узел " + short(v.Node)
	}
}

func (c *Core) nodeLabel(id string) string {
	if id == store.SelWarp {
		return "WARP"
	}
	if rec, err := c.st.Node(id); err == nil {
		return fmt.Sprintf("%s %s:%d", rec.Proto, rec.Server, rec.Port)
	}
	return short(id)
}

// ruleTestUserSets — свои списки (тег → файл), как их получит движок.
func (c *Core) ruleTestUserSets() map[string]string {
	if c.cfg.TUN.UserSets != nil {
		return c.cfg.TUN.UserSets
	}
	dir := c.cfg.TUN.RuleSetDir
	if dir == "" {
		dir = filepath.Join(c.cfg.StateDir, "rulesets")
	}
	return userSetDefs(c.st, dir)
}

// ruleTestEngine возвращает движок с таблицей маршрута: работающий (VPN включён) или временный из сохранённых правил.
func (c *Core) ruleTestEngine() (eng *engine.Engine, tmap tunRuleMap, rules []RouteRule, kind string, done func(), err error) {
	if c.cfg.TUN.Enabled {
		return c.eng, c.cfg.tunMap, c.cfg.TUN.UserRules, "live", func() {}, nil
	}
	rules, err = c.RouteRules()
	if err != nil {
		return nil, tunRuleMap{}, nil, "", nil, err
	}
	cc := c.cfg
	cc.TUN.Enabled = true
	cc.TUN.UserRules = rules
	cc.TUN.UserSets = nil
	cc.TUN.FakeIP, cc.TUN.FakeIPCache = false, "" // кэш FakeIP принадлежит работающему ядру
	if err = prepareTUN(&cc); err != nil {
		return nil, tunRuleMap{}, nil, "", nil, err
	}
	cc.TUN.UserSets = userSetDefs(c.st, cc.TUN.RuleSetDir)
	cfg := map[string]any{
		"log":       map[string]any{"disabled": true},
		"inbounds":  []any{},
		"outbounds": []any{map[string]any{"type": "direct", "tag": OutDirect}, map[string]any{"type": "switch", "tag": OutActive}, map[string]any{"type": "dispatch", "tag": OutApp, "default": OutActive}},
		"route":     map[string]any{"final": OutApp},
	}
	tmap = applyTUN(cfg, cc.TUN)
	delete(cfg, "inbounds") // без входов: ничего не слушаем и TUN не создаём
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, tunRuleMap{}, nil, "", nil, err
	}
	eng, err = engine.NewFromJSON("error", raw)
	if err != nil {
		return nil, tunRuleMap{}, nil, "", nil, fmt.Errorf("временный движок для проверки: %w", err)
	}
	return eng, tmap, rules, "temp", func() { _ = eng.Close() }, nil
}

// ruleTestHave — какие части запроса известны.
type ruleTestHave struct{ port, network, process, path, ip, name bool }

// unknownFor перечисляет виды условий правила, которые по запросу проверить нельзя (по ним правило могло бы сработать).
func (m RouteMatch) unknownFor(h ruleTestHave) []string {
	var out []string
	add := func(s string, cond bool) {
		if !cond {
			return
		}
		for _, x := range out {
			if x == s {
				return
			}
		}
		out = append(out, s)
	}
	add("port", (len(m.Port)+len(m.PortRange) > 0) && !h.port)
	add("network", m.Network != "" && !h.network)
	add("process", len(m.ProcessName) > 0 && !h.process)
	add("process", len(m.ProcessPath)+len(m.ProcessPathRegex) > 0 && !h.path)
	add("process", len(m.PackageName) > 0)
	add("source", len(m.SourceIPCIDR)+len(m.SourcePort)+len(m.SourcePortRange) > 0 || m.SourceIPIsPrivate)
	add("protocol", len(m.Protocol) > 0)
	add("wifi", len(m.WifiSSID)+len(m.WifiBSSID) > 0)
	add("address", (len(m.IPCIDR) > 0 || m.IPIsPrivate || m.IPVersion != 0) && !h.ip)
	for _, s := range m.RuleSet {
		add("address", !strings.HasPrefix(s, "geosite-") && !h.ip)
	}
	add("name", len(m.Domain)+len(m.DomainSuffix)+len(m.DomainKeyword)+len(m.DomainRegex) > 0 && !h.name)
	return out
}
