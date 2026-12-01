package core

import (
	"context"
	"testing"
	"time"

	"brod/store"
)

func putCountry(t *testing.T, c *Core, id, country string) {
	t.Helper()
	if err := c.st.PutExitInfo(store.ExitInfoRec{Node: id, IP: "198.51.100.1", Country: country, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

// seedBest делает три живых узла: быстрый российский, средний без известной страны, медленный нидерландский.
func seedBest(t *testing.T, c *Core) (ru, unk, nl string) {
	t.Helper()
	ru, unk, nl = addNode(t, c, "ru"), addNode(t, c, "unk"), addNode(t, c, "nl")
	now := time.Now()
	_ = c.st.Record([]store.Row{
		{Node: ru, Net: c.netKey(), NodeClass: "direct/tcp/none", Level: 2, OK: true, LatencyMs: 20, At: now},
		{Node: unk, Net: c.netKey(), NodeClass: "direct/tcp/none", Level: 2, OK: true, LatencyMs: 300, At: now},
		{Node: nl, Net: c.netKey(), NodeClass: "direct/tcp/none", Level: 2, OK: true, LatencyMs: 900, At: now},
	})
	_ = c.st.PutSpeed(store.SpeedRec{Node: ru, KBps: 8192, At: now})
	putCountry(t, c, ru, "RU")
	putCountry(t, c, nl, "NL")
	return
}

func TestAvoidRUDefaultOnAndValidated(t *testing.T) {
	c := startCore(t, t.TempDir())
	if !c.AvoidRU() {
		t.Fatal("по умолчанию настройка должна быть включена")
	}
	if s, _ := c.Settings(); s[SetAvoidRU] != "1" {
		t.Fatalf("в списке настроек умолчание = %q", s[SetAvoidRU])
	}
	if err := c.SetSetting(SetAvoidRU, "2", "user"); err == nil {
		t.Fatal("значение 2 должно отклоняться")
	}
	if err := c.SetSetting(SetAvoidRU, "0", "user"); err != nil || c.AvoidRU() {
		t.Fatalf("выключение: %v, включено=%v", err, c.AvoidRU())
	}
}

func TestBestNodesSkipsRUKeepsUnknownCountry(t *testing.T) {
	c := startCore(t, t.TempDir())
	ru, unk, nl := seedBest(t, c)
	best, err := c.BestNodes(10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, v := range best {
		got[v.ID] = true
	}
	if got[ru] || !got[unk] || !got[nl] {
		t.Fatalf("ожидались unk и nl без ru: %v", got)
	}
	if v, err := c.ConnectBest("user"); err != nil || v.ID == ru {
		t.Fatalf("ConnectBest выбрал %v (%v)", v.ID, err)
	}
	// выключено: прежнее поведение, быстрый российский снова первый
	_ = c.SetSetting(SetAvoidRU, "0", "user")
	if best, _ = c.BestNodes(10); len(best) != 3 || best[0].ID != ru {
		t.Fatalf("при выключенной настройке порядок прежний: %+v", best)
	}
}

// Остались одни российские: автоподбор не выбирает их и возвращает ошибку, а явный Connect работает.
func TestOnlyRUAutoRefusesExplicitConnectWorks(t *testing.T) {
	c := startCore(t, t.TempDir())
	ru := addNode(t, c, "ru")
	_ = c.st.Record([]store.Row{{Node: ru, Net: c.netKey(), NodeClass: "direct/tcp/none", Level: 2, OK: true, LatencyMs: 20, At: time.Now()}})
	putCountry(t, c, ru, "ru") // регистр не важен
	if _, err := c.ConnectBest("user"); err == nil {
		t.Fatal("единственный российский узел автоподбор выбирать не должен")
	}
	if err := c.Connect(ru, "user"); err != nil {
		t.Fatalf("явный выбор российского узла должен работать: %v", err)
	}
	if sel, _ := c.st.Selection(store.ScopeActive); sel.Node != ru {
		t.Fatalf("выбор: %+v", sel)
	}
}

// Альтернативы и автозамена не берут российские узлы; активный российский узел заменяется на нероссийский.
func TestAlternativesAndAutoSwapSkipRU(t *testing.T) {
	lv, fc := &liveness{ok: true}, newFakeCheck()
	c := healthCore(t, lv, fc)
	active := addNode(t, c, "active")
	ru, nl := addNode(t, c, "ru"), addNode(t, c, "nl")
	fc.ok[ru], fc.ok[nl] = true, true
	putCountry(t, c, active, "RU")
	putCountry(t, c, ru, "RU")
	putCountry(t, c, nl, "NL")
	seedFresh(t, c, ru, nl)
	_ = c.Connect(active, "user")

	alts, err := c.Alternatives(context.Background(), 3)
	if err != nil || len(alts) != 1 || alts[0].Node.ID != nl {
		t.Fatalf("альтернативы: %+v %v", alts, err)
	}
	if got := c.liveStandby(context.Background(), active); got != nil { // резерв ещё не собирали, а запасные в базе уже без RU
		for _, g := range got {
			if g.Node.ID == ru {
				t.Fatal("в резерве российский узел")
			}
		}
	}
	c.health.mu.Lock()
	c.health.degraded, c.health.since = true, time.Now().Add(-time.Hour)
	c.health.mu.Unlock()
	_ = c.SetSetting(SetDegradeAction, "auto", "user")
	c.maybeAutoSwap(active, []string{ru, nl}) // даже если российский попал в список запасных, берётся нероссийский
	if sel, _ := c.st.Selection(store.ScopeActive); sel.Node != nl {
		t.Fatalf("автозамена выбрала %q, нужен нероссийский %q", sel.Node, nl)
	}

	// выключено: российский допустим
	_ = c.SetSetting(SetAvoidRU, "0", "user")
	if alts, _ = c.Alternatives(context.Background(), 3); len(alts) != 1 || alts[0].Node.ID != ru { // активный теперь nl, остался только российский
		t.Fatalf("при выключенной настройке российский допустим: %+v", alts)
	}
}
