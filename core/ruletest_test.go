package core

import (
	"strings"
	"testing"
)

func TestParseRuleTestTarget(t *testing.T) {
	cases := []struct {
		in         RuleTestReq
		kind, host string
		port       int
		proc       string
		bad        bool
	}{
		{RuleTestReq{Target: "Example.COM"}, "domain", "example.com", 0, "", false},
		{RuleTestReq{Target: "example.com:8443"}, "domain", "example.com", 8443, "", false},
		{RuleTestReq{Target: "1.2.3.4"}, "ip", "1.2.3.4", 0, "", false},
		{RuleTestReq{Target: "[2001:db8::1]:443"}, "ip", "2001:db8::1", 443, "", false},
		{RuleTestReq{Target: "curl"}, "process", "", 0, "curl", false},
		{RuleTestReq{Target: "discord.exe"}, "process", "", 0, "discord.exe", false},
		{RuleTestReq{Target: "firefox", Kind: "process"}, "process", "", 0, "firefox", false},
		{RuleTestReq{Process: "curl"}, "process", "", 0, "curl", false},
		{RuleTestReq{Target: "x", Kind: "ip"}, "", "", 0, "", true},
		{RuleTestReq{}, "", "", 0, "", true},
	}
	for _, c := range cases {
		k, h, p, pr, err := parseRuleTestTarget(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("%+v: ждали ошибку", c.in)
			}
			continue
		}
		if err != nil || k != c.kind || h != c.host || p != c.port || pr != c.proc {
			t.Errorf("%+v: %s %s %d %s %v", c.in, k, h, p, pr, err)
		}
	}
}

// Проверка идёт по настоящей таблице маршрута движка (временный движок, VPN выключен).
func TestRuleTestUserRules(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	rules := []RouteRule{
		{ID: "r1", Title: "Реклама", Enabled: true, Action: ActionBlock, Match: RouteMatch{DomainSuffix: []string{"ads.example"}}},
		{ID: "r2", Title: "Выключено", Enabled: false, Action: ActionBlock, Match: RouteMatch{DomainSuffix: []string{"off.example"}}},
		{ID: "r3", Title: "Свои напрямую", Enabled: true, Action: ActionDirect, Match: RouteMatch{DomainSuffix: []string{"my.example"}, Port: []int{443}}},
		{ID: "r4", Title: "Через выход", Enabled: true, Action: ActionProxy, Match: RouteMatch{DomainKeyword: []string{"stream"}}},
		{ID: "r5", Title: "Подсеть", Enabled: true, Action: ActionDirect, Match: RouteMatch{IPCIDR: []string{"203.0.113.0/24"}}},
		{ID: "r6", Title: "Процесс", Enabled: true, Action: ActionBlock, Match: RouteMatch{ProcessName: []string{"badapp"}}},
	}
	if err := c.PutRouteRules(rules, "test"); err != nil {
		t.Fatal(err)
	}

	got, err := c.RuleTest(RuleTestReq{Target: "x.ads.example"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Engine != "temp" || got.Layer != "user" || got.RuleID != "r1" || got.RuleNo != 1 || got.Action != ActionBlock || got.Exit != "block" {
		t.Fatalf("блок: %+v", got)
	}

	// выключенное правило не срабатывает: идёт дальше по таблице (итог режима)
	got, err = c.RuleTest(RuleTestReq{Target: "off.example"})
	if err != nil {
		t.Fatal(err)
	}
	if got.RuleID == "r2" || got.Action == ActionBlock {
		t.Fatalf("выключенное сработало: %+v", got)
	}

	// порт задан: правило с портом срабатывает; не задан: не срабатывает и попадает в «зависит от»
	got, _ = c.RuleTest(RuleTestReq{Target: "a.my.example:443"})
	if got.RuleID != "r3" || got.Action != ActionDirect || got.Exit != "direct" || got.Port != 443 {
		t.Fatalf("direct: %+v", got)
	}
	got, _ = c.RuleTest(RuleTestReq{Target: "a.my.example"})
	if got.RuleID == "r3" {
		t.Fatalf("правило с портом сработало без порта: %+v", got)
	}
	var dep bool
	for _, d := range got.Depends {
		if d.ID == "r3" && len(d.Needs) == 1 && d.Needs[0] == "port" {
			dep = true
		}
	}
	if !dep {
		t.Fatalf("r3 должно быть в «зависит от port»: %+v", got.Depends)
	}

	got, _ = c.RuleTest(RuleTestReq{Target: "livestream.example.org"})
	if got.RuleID != "r4" || got.Action != ActionProxy || got.Exit == "" || got.ExitLabel == "" {
		t.Fatalf("proxy: %+v", got)
	}

	got, _ = c.RuleTest(RuleTestReq{Target: "203.0.113.7"})
	if got.RuleID != "r5" || got.Kind != "ip" || got.Action != ActionDirect {
		t.Fatalf("ip: %+v", got)
	}

	got, _ = c.RuleTest(RuleTestReq{Target: "badapp"})
	if got.RuleID != "r6" || got.Kind != "process" || got.Action != ActionBlock || !strings.Contains(got.Note, "процесс") {
		t.Fatalf("процесс: %+v", got)
	}

	// частный адрес: встроенное правило стоит выше правил пользователя
	got, _ = c.RuleTest(RuleTestReq{Target: "192.168.1.1"})
	if got.Layer != "builtin" || got.Action != ActionDirect {
		t.Fatalf("частный адрес: %+v", got)
	}
	// ничего не подошло: итог режима (по умолчанию «только заблокированное»: напрямую)
	got, _ = c.RuleTest(RuleTestReq{Target: "nothing.example.net"})
	if got.Layer != "final" || got.Action != ActionDirect {
		t.Fatalf("final: %+v", got)
	}
}

func TestRuleTestViaRule(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	if err := c.PutRouteRules([]RouteRule{{ID: "v1", Enabled: true, Action: ActionProxy, Via: &RouteVia{Kind: ViaCountry, Country: "NL"},
		Match: RouteMatch{DomainSuffix: []string{"nl.example"}}}}, "test"); err != nil {
		t.Fatal(err)
	}
	got, err := c.RuleTest(RuleTestReq{Target: "www.nl.example"})
	if err != nil {
		t.Fatal(err)
	}
	if got.RuleID != "v1" || got.Action != ActionProxy || !strings.Contains(got.ExitLabel, "страна NL") {
		t.Fatalf("%+v", got)
	}
}

func TestRuleTestBadInput(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	for _, r := range []RuleTestReq{{}, {Target: "a.com", Network: "icmp"}, {Target: "a.com", Port: 70000}} {
		if _, err := c.RuleTest(r); err == nil {
			t.Errorf("%+v: ждали ошибку", r)
		}
	}
}

// Встроенные списки участвуют так же, как в боевом движке: банк идёт напрямую, заблокированное в РФ — через выход.
func TestRuleTestBuiltinSets(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	got, err := c.RuleTest(RuleTestReq{Target: "www.sberbank.ru"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Layer != "builtin" || got.Action != ActionDirect {
		t.Fatalf("банк: %+v", got)
	}
	got, _ = c.RuleTest(RuleTestReq{Target: "www.youtube.com"})
	if got.Layer != "builtin" || got.Action != ActionProxy {
		t.Fatalf("youtube: %+v", got)
	}
}

// Сопоставление сработавшего правила соединения с правилом пользователя идёт по месту в таблице маршрута, а не по тексту.
func TestConnRuleMapping(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	rules := []RouteRule{
		{ID: "a", Title: "Первое", Enabled: true, Action: ActionDirect, Match: RouteMatch{DomainSuffix: []string{"a.example"}}},
		{ID: "b", Title: "Второе", Enabled: false, Action: ActionDirect, Match: RouteMatch{DomainSuffix: []string{"off.example"}}}, // выключено: в таблице его нет
		{ID: "c", Title: "Третье", Enabled: true, Action: ActionBlock, Match: RouteMatch{DomainSuffix: []string{"c.example"}}},
	}
	if err := c.PutRouteRules(rules, "test"); err != nil {
		t.Fatal(err)
	}
	eng, tmap, urs, _, done, err := c.ruleTestEngine()
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if len(tmap.IDs) != 2 || tmap.IDs[0] != "a" || tmap.IDs[1] != "c" {
		t.Fatalf("карта правил: %+v", tmap)
	}
	r := eng.RuleAt(tmap.From + 1)
	if layer, no, title, text := connRuleIn(eng, tmap, urs, r); layer != "user" || no != 3 || title != "Третье" || text == "" {
		t.Fatalf("правило пользователя: %s %d %q %q", layer, no, title, text)
	}
	if layer, no, _, _ := connRuleIn(eng, tmap, urs, eng.RuleAt(0)); layer != "builtin" || no != 0 {
		t.Fatalf("встроенное: %s %d", layer, no)
	}
	if eng.RuleAt(-1) != nil || eng.RuleAt(1000) != nil {
		t.Fatal("RuleAt вне таблицы")
	}
}
