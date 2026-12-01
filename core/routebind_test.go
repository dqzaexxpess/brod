package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"brod/aggregator"
	"brod/store"
)

func nodeOf(t *testing.T, c *Core, source string) []string {
	t.Helper()
	ns, err := c.st.Nodes(store.NodeFilter{Source: source})
	if err != nil || len(ns) == 0 {
		t.Fatalf("узлов источника %s нет: %v", source, err)
	}
	var ids []string
	for _, n := range ns {
		ids = append(ids, n.ID)
	}
	return ids
}

func activeName(t *testing.T, c *Core) string {
	t.Helper()
	ps, _ := c.RouteProfiles()
	for _, p := range ps {
		if p.Active {
			return p.Name
		}
	}
	return ""
}

func twoSources(t *testing.T) (*Core, *feed) {
	t.Helper()
	f := newFeed()
	f.set("A", vlessLink(1), vlessLink(2))
	f.set("B", vlessLink(3))
	c := refreshCore(t, f, "A", "B")
	if _, err := c.Refresh(context.Background(), "user"); err != nil {
		t.Fatal(err)
	}
	return c, f
}

func TestSourceBindingSwitchesAndReverts(t *testing.T) {
	c, _ := twoSources(t)
	putRules(t, c, simpleRule("home.example", ActionDirect))
	games, err := c.ImportRouteProfile(`[{"enabled":true,"action":"proxy","match":{"domain":["game.example"]}}]`, "Игры", "user")
	if err != nil {
		t.Fatal(err)
	}
	a, b := nodeOf(t, c, "A"), nodeOf(t, c, "B")

	// без привязок ничего не происходит
	if ch, err := c.ApplyNodeProfile(a[0], "user"); err != nil || ch {
		t.Fatalf("без привязок: %v %v", ch, err)
	}
	if err := c.SetSourceRouteProfile("нет", games.ID, "user"); err == nil {
		t.Fatal("привязка к несуществующему источнику должна отклоняться")
	}
	if err := c.SetSourceRouteProfile("A", "нет", "user"); err == nil {
		t.Fatal("привязка несуществующего профиля должна отклоняться")
	}
	if err := c.SetSourceRouteProfile("A", games.ID, "user"); err != nil {
		t.Fatal(err)
	}
	// узел источника A: включается «Игры», правила подменены
	if ch, err := c.ApplyNodeProfile(a[0], "user"); err != nil || !ch {
		t.Fatalf("A: %v %v", ch, err)
	}
	if activeName(t, c) != "Игры" {
		t.Fatalf("активный: %s", activeName(t, c))
	}
	if rs, _ := c.RouteRules(); len(rs) != 1 || rs[0].Match.Domain[0] != "game.example" {
		t.Fatalf("правила: %+v", rs)
	}
	// другой узел того же источника и повтор — без лишнего переключения
	for _, id := range []string{a[len(a)-1], a[0]} {
		if ch, err := c.ApplyNodeProfile(id, "user"); err != nil || ch {
			t.Fatalf("тот же источник: %v %v", ch, err)
		}
	}
	// узел без привязки: возврат к прежнему профилю, его правила целы
	if ch, err := c.ApplyNodeProfile(b[0], "user"); err != nil || !ch {
		t.Fatalf("B: %v %v", ch, err)
	}
	if activeName(t, c) != "Основной" {
		t.Fatalf("после возврата: %s", activeName(t, c))
	}
	if rs, _ := c.RouteRules(); len(rs) != 1 || rs[0].Match.Domain[0] != "home.example" {
		t.Fatalf("правила после возврата: %+v", rs)
	}
	if ch, _ := c.ApplyNodeProfile(b[0], "user"); ch {
		t.Fatal("повторное подключение узла без привязки не должно ничего менять")
	}
	// ручной выбор забывает «возврат»: профиль пользователя остаётся
	if _, err := c.ApplyNodeProfile(a[0], "user"); err != nil {
		t.Fatal(err)
	}
	if err := c.ActivateRouteProfile("main", "user"); err != nil {
		t.Fatal(err)
	}
	if ch, _ := c.ApplyNodeProfile(b[0], "user"); ch || activeName(t, c) != "Основной" {
		t.Fatalf("ручной выбор должен остаться: %s", activeName(t, c))
	}
	// удаление профиля чистит привязку
	if err := c.DeleteRouteProfile(games.ID, "user"); err != nil {
		t.Fatal(err)
	}
	if bind, _, _ := c.SourceRouteProfiles(); len(bind) != 0 {
		t.Fatalf("привязка осталась: %v", bind)
	}
}

func TestSourceBindingDoesNotLoseRulesOnChainOfBoundSources(t *testing.T) {
	c, _ := twoSources(t)
	putRules(t, c, simpleRule("home.example", ActionDirect))
	pa, _ := c.ImportRouteProfile(`[{"enabled":true,"action":"proxy","match":{"domain":["a.example"]}}]`, "ПА", "user")
	pb, _ := c.ImportRouteProfile(`[{"enabled":true,"action":"proxy","match":{"domain":["b.example"]}}]`, "ПБ", "user")
	_ = c.SetSourceRouteProfile("A", pa.ID, "user")
	_ = c.SetSourceRouteProfile("B", pb.ID, "user")
	a, b := nodeOf(t, c, "A"), nodeOf(t, c, "B")
	for _, id := range []string{a[0], b[0], a[0]} {
		if ch, err := c.ApplyNodeProfile(id, "user"); err != nil || !ch {
			t.Fatalf("%v %v", ch, err)
		}
	}
	if activeName(t, c) != "ПА" {
		t.Fatalf("активный: %s", activeName(t, c))
	}
	// снятие привязки: при следующем узле без привязки возврат к «Основной», а не к ПБ
	_ = c.SetSourceRouteProfile("A", "", "user")
	if ch, _ := c.ApplyNodeProfile(a[0], "user"); !ch || activeName(t, c) != "Основной" {
		t.Fatalf("возврат в исходный: %s", activeName(t, c))
	}
	if rs, _ := c.RouteRules(); len(rs) != 1 || rs[0].Match.Domain[0] != "home.example" {
		t.Fatalf("правила пользователя потеряны: %+v", rs)
	}
}

func TestBackupCarriesSourceBindings(t *testing.T) {
	a, _ := twoSources(t)
	p, _ := a.ImportRouteProfile(`[{"enabled":true,"action":"proxy","match":{"domain":["game.example"]}}]`, "Игры", "user")
	if err := a.SetSourceRouteProfile("B", p.ID, "user"); err != nil {
		t.Fatal(err)
	}
	b, err := a.ExportBackup()
	if err != nil {
		t.Fatal(err)
	}
	if b.ProfileBindings["B"] != "Игры" {
		t.Fatalf("привязки в копии: %v", b.ProfileBindings)
	}
	raw, _ := json.Marshal(b)
	var b2 Backup
	if err := json.Unmarshal(raw, &b2); err != nil {
		t.Fatal(err)
	}
	c, _ := twoSources(t)
	rep, err := c.ImportBackup(b2, "user")
	if err != nil || len(rep.Skipped) != 0 {
		t.Fatalf("восстановление: %+v %v", rep, err)
	}
	bind, _, _ := c.SourceRouteProfiles()
	ps, _ := c.RouteProfiles()
	name := ""
	for _, x := range ps {
		if x.ID == bind["B"] {
			name = x.Name
		}
	}
	if name != "Игры" {
		t.Fatalf("привязка после восстановления: %v, профили %v", bind, ps)
	}
	// старая копия без привязок снимает прежние (профили заменены, их id устарели)
	b2.ProfileBindings = nil
	if _, err := c.ImportBackup(b2, "user"); err != nil {
		t.Fatal(err)
	}
	if bind, _, _ := c.SourceRouteProfiles(); len(bind) != 0 {
		t.Fatalf("привязки должны сняться: %v", bind)
	}
	// привязка к источнику, которого нет, пропускается с пояснением
	b2.ProfileBindings = map[string]string{"Призрак": "Игры"}
	rep, _ = c.ImportBackup(b2, "user")
	if len(rep.Skipped) != 1 || !strings.Contains(rep.Skipped[0], "Призрак") {
		t.Fatalf("пропуск: %+v", rep.Skipped)
	}
}

func happLink(doc string) string {
	return "happ://routing/onadd/" + base64.StdEncoding.EncodeToString([]byte(doc))
}

const happDoc = `{"Name":"Россия","GlobalProxy":"true","RouteOrder":"block-proxy-direct",
 "DirectSites":["geosite:category-ru","domain:yandex.ru","full:www.sber.example","keyword:vk","geosite:no-such-list","example.org"],
 "DirectIp":["geoip:ru","geoip:private","10.0.0.0/8","geoip:xx"],
 "ProxySites":["domain:youtube.com","regexp:^.*$"],
 "BlockSites":["domain:ads.example"],"BlockIp":["0.0.0.0/0"]}`

func TestHappRoutingConversion(t *testing.T) {
	doc, notes, err := parseProfileText(happLink(happDoc))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Name != "Россия" {
		t.Fatalf("название: %q", doc.Name)
	}
	var actions []string
	got := map[string]RouteMatch{}
	for _, r := range doc.Rules {
		if !r.Enabled {
			t.Fatalf("правило выключено: %+v", r)
		}
		actions = append(actions, r.Action)
		got[r.Action+"|"+r.Title] = r.Match
	}
	// порядок block, proxy, direct
	order := strings.Join(actions, ",")
	if !strings.HasPrefix(order, "block,proxy,direct") {
		t.Fatalf("порядок действий: %s", order)
	}
	find := func(sub string) RouteMatch {
		for k, v := range got {
			if strings.Contains(k, sub) {
				return v
			}
		}
		t.Fatalf("нет правила %q среди %v", sub, got)
		return RouteMatch{}
	}
	if m := find("direct|Напрямую: домены с поддоменами"); len(m.DomainSuffix) != 2 || m.DomainSuffix[0] != "yandex.ru" || m.DomainSuffix[1] != "example.org" {
		t.Fatalf("суффиксы: %+v", m)
	}
	if m := find("direct|Напрямую: списки доменов"); len(m.RuleSet) != 1 || m.RuleSet[0] != "geosite-category-ru" {
		t.Fatalf("списки доменов: %+v", m)
	}
	if m := find("direct|Напрямую: списки адресов"); len(m.RuleSet) != 1 || m.RuleSet[0] != "geoip-ru" {
		t.Fatalf("списки адресов: %+v", m)
	}
	if m := find("direct|Напрямую: частные адреса"); !m.IPIsPrivate {
		t.Fatalf("частные: %+v", m)
	}
	if m := find("direct|Напрямую: подсети"); len(m.IPCIDR) != 1 || m.IPCIDR[0] != "10.0.0.0/8" {
		t.Fatalf("подсети: %+v", m)
	}
	n := strings.Join(notes, "|")
	for _, want := range []string{"geosite:no-such-list", "geoip:xx", "слишком широкое регулярное", "слишком широкая подсеть 0.0.0.0/0", "GlobalProxy"} {
		if !strings.Contains(n, want) {
			t.Errorf("в пропущенном нет %q: %s", want, n)
		}
	}
}

func TestHappRoutingFormatsAndRouteOrder(t *testing.T) {
	doc := `{"Name":"x","RouteOrder":"direct-proxy-block","DirectSites":["domain:a.example"],"ProxySites":["domain:b.example"],"BlockSites":["domain:c.example"]}`
	for _, text := range []string{
		happLink(doc),
		strings.Replace(happLink(doc), "onadd", "add", 1),
		"happ://routing/onadd/" + base64.RawURLEncoding.EncodeToString([]byte(doc)),
		doc, // сам JSON без ссылки
	} {
		d, _, err := parseProfileText(text)
		if err != nil {
			t.Fatalf("%.40s: %v", text, err)
		}
		if len(d.Rules) != 3 || d.Rules[0].Action != "direct" || d.Rules[1].Action != "proxy" || d.Rules[2].Action != "block" {
			t.Fatalf("порядок RouteOrder: %+v", d.Rules)
		}
	}
	// битое — ошибка, а не пустой профиль; пустой профиль тоже отклоняется
	for _, bad := range []string{"happ://routing/onadd/!!!", happLink(`{"DirectSites":[]}`), happLink(`{"DirectSites":"domain:a.example","ProxyIp":[1]}`), happLink(`{"DirectSites":["domain:bad domain"]}`)} {
		if _, _, err := parseProfileText(bad); err == nil {
			t.Fatalf("%.50s: должна быть ошибка", bad)
		}
	}
	// Brod-формат разбирается как раньше
	if _, _, err := parseProfileText(`[{"enabled":true,"action":"block","match":{"domain":["x.example"]}}]`); err != nil {
		t.Fatal(err)
	}
}

func TestRouteOfferFromSubscriptionNeedsConfirmation(t *testing.T) {
	c, f := twoSources(t)
	putRules(t, c, simpleRule("home.example", ActionDirect))
	before, _ := c.RouteRules()
	f.meta = map[string]aggregator.Meta{"A": {Routing: happLink(happDoc)}}
	if _, err := c.Refresh(context.Background(), "auto"); err != nil {
		t.Fatal(err)
	}
	offers := c.RouteOffers()
	if len(offers) != 1 || offers[0].Source != "A" || offers[0].Name != "Россия" || len(offers[0].Rules) == 0 || len(offers[0].Notes) == 0 {
		t.Fatalf("предложения: %+v", offers)
	}
	// ничего не создано и не включено
	if got := strings.Join(profileNames(t, c), ","); got != "Основной*" {
		t.Fatalf("профили до подтверждения: %s", got)
	}
	if bind, _, _ := c.SourceRouteProfiles(); len(bind) != 0 {
		t.Fatalf("привязка без подтверждения: %v", bind)
	}
	if rs, _ := c.RouteRules(); len(rs) != len(before) {
		t.Fatalf("правила изменились без подтверждения: %+v", rs)
	}
	// тот же заголовок при следующем обновлении не дублирует предложение; отклонённое не возвращается
	_, _ = c.Refresh(context.Background(), "auto")
	if len(c.RouteOffers()) != 1 {
		t.Fatalf("дубликат: %+v", c.RouteOffers())
	}
	if err := c.DismissRouteOffer("A"); err != nil {
		t.Fatal(err)
	}
	_, _ = c.Refresh(context.Background(), "auto")
	if len(c.RouteOffers()) != 0 {
		t.Fatal("отклонённое предложение вернулось")
	}
	if err := c.DismissRouteOffer("A"); err == nil {
		t.Fatal("повторное отклонение: ждали ошибку")
	}
	// источник прислал другой профиль: новое предложение; принимаем с привязкой
	f.meta["A"] = aggregator.Meta{Routing: `{"v":1,"name":"Мои","rules":[{"enabled":true,"action":"proxy","match":{"domain":["x.example"]}}]}`}
	_, _ = c.Refresh(context.Background(), "auto")
	if o := c.RouteOffers(); len(o) != 1 || o[0].Name != "Мои" {
		t.Fatalf("новое предложение: %+v", o)
	}
	info, err := c.AcceptRouteOffer("A", "", true, "user")
	if err != nil || info.Name != "Мои" || info.Active {
		t.Fatalf("принятие: %+v %v", info, err)
	}
	if got := strings.Join(profileNames(t, c), ","); got != "Основной*,Мои" {
		t.Fatalf("профили после принятия: %s", got)
	}
	if bind, _, _ := c.SourceRouteProfiles(); bind["A"] != info.ID {
		t.Fatalf("привязка: %v", bind)
	}
	if len(c.RouteOffers()) != 0 {
		t.Fatal("принятое предложение осталось в списке")
	}
	if _, err := c.AcceptRouteOffer("A", "", false, "user"); err == nil {
		t.Fatal("повторное принятие: ждали ошибку")
	}
}

func TestRouteOfferRejectsUnsafeAndBroken(t *testing.T) {
	c, f := twoSources(t)
	cases := map[string]string{
		"битый":                 "not a profile",
		"неверное правило":      `{"v":1,"rules":[{"enabled":true,"action":"teleport","match":{"domain":["x.example"]}}]}`,
		"direct на всё":         `{"v":1,"rules":[{"enabled":true,"action":"direct","match":{"domain_regex":[".*"]}}]}`,
		"block на всю сеть":     `{"v":1,"rules":[{"enabled":true,"action":"block","match":{"ip_cidr":["0.0.0.0/0"]}}]}`,
		"неизвестное поле":      `{"v":1,"rules":[{"enabled":true,"action":"block","match":{"domain":["x.example"]},"evil":1}]}`,
		"пустой список правил":  `{"v":1,"rules":[]}`,
		"неизвестная версия":    `{"v":9,"rules":[{"enabled":true,"action":"block","match":{"domain":["x.example"]}}]}`,
		"слишком большой набор": "happ://routing/onadd/" + strings.Repeat("A", maxShareSize+1),
	}
	for name, text := range cases {
		f.meta = map[string]aggregator.Meta{"A": {Routing: text}}
		_, _ = c.Refresh(context.Background(), "auto")
		if o := c.RouteOffers(); len(o) != 0 {
			t.Fatalf("%s: предложение принято: %+v", name, o)
		}
	}
	// широкое proxy-правило — законно (всё через VPN), предложение принимается
	f.meta = map[string]aggregator.Meta{"A": {Routing: `{"v":1,"rules":[{"enabled":true,"action":"proxy","match":{"ip_cidr":["0.0.0.0/0"]}}]}`}}
	_, _ = c.Refresh(context.Background(), "auto")
	if o := c.RouteOffers(); len(o) != 1 {
		t.Fatalf("proxy на всё: %+v", o)
	}
	// удаление источника убирает его предложение и привязку
	p, _ := c.AcceptRouteOffer("A", "", true, "user")
	_ = p
	if err := c.RemoveSource("A", "user"); err != nil {
		t.Fatal(err)
	}
	if bind, _, _ := c.SourceRouteProfiles(); len(bind) != 0 {
		t.Fatalf("привязка удалённого источника: %v", bind)
	}
}
