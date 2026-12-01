package core

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"brod/aggregator"
	"brod/engine"
	"brod/prober"
	"brod/store"
	"brod/tgproxy"
)

type driftRig struct {
	c        *Core
	f        *feed
	restarts atomic.Int32
	probes   atomic.Int32
	alive    atomic.Bool
}

func newDriftRig(t *testing.T, mutate func(*Config)) *driftRig {
	t.Helper()
	r := &driftRig{f: newFeed()}
	r.alive.Store(true)
	cfg := Config{StateDir: t.TempDir(), AppPort: nextPort(), LogLevel: "error", Fetch: r.f.fetch,
		SeedSources: []aggregator.Source{{Name: "A", URL: "http://a.invalid/", Priority: 1}},
		TGProbe:     func(context.Context, tgproxy.Proxy) tgproxy.Result { return tgproxy.Result{Class: "connect"} },
		HealthFails: 2, UserSwapGrace: -1,
		OnNodeChanged: func() { r.restarts.Add(1) },
		Liveness: func(context.Context, *engine.Probe) prober.Result {
			r.probes.Add(1)
			if r.alive.Load() {
				return prober.Result{Level: 2, OK: true, LatencyMs: 30}
			}
			return prober.Result{Level: 2, Class: prober.ClassTimeout}
		}}
	if mutate != nil {
		mutate(&cfg)
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	r.c = c
	return r
}

// тот же узел (ключ дедупликации: протокол, адрес, порт, id, транспорт, путь, SNI), другой отпечаток uTLS
func vlessSNI(n int, fp string) string {
	return strings.Replace(vlessLink(n), "&type=tcp", "&fp="+fp+"&type=tcp", 1)
}

func eventCount(c *Core, kind, change string) int {
	evs, _ := c.st.Events(0, 0)
	n := 0
	for _, e := range evs {
		if e.Kind == kind && strings.Contains(e.Detail, `"change":"`+change+`"`) {
			n++
		}
	}
	return n
}

func TestNodeParamsChangedRequestsRestartOnceInWindow(t *testing.T) {
	if idOf(t, vlessLink(1)) != idOf(t, vlessSNI(1, "chrome")) {
		t.Fatal("тест не проверяет «параметры сменились при том же id»: идентификаторы разные")
	}
	r := newDriftRig(t, nil)
	r.f.set("A", vlessLink(1), vlessLink(2))
	if _, err := r.c.Refresh(context.Background(), "auto"); err != nil {
		t.Fatal(err)
	}
	if err := r.c.Connect(idOf(t, vlessLink(1)), "user"); err != nil {
		t.Fatal(err)
	}
	// без изменений: перезапуска нет
	r.c.Refresh(context.Background(), "auto")
	if r.restarts.Load() != 0 {
		t.Fatal("перезапуск без изменений")
	}
	// другой, не выбранный узел изменился: тоже нет
	r.f.set("A", vlessLink(1), vlessSNI(2, "firefox"))
	r.c.Refresh(context.Background(), "auto")
	if r.restarts.Load() != 0 {
		t.Fatal("перезапуск из-за узла, который никто не использует")
	}
	// активный узел сменил параметры
	r.f.set("A", vlessSNI(1, "chrome"), vlessLink(2))
	r.c.Refresh(context.Background(), "auto")
	waitFor(t, "перезапуск", func() bool { return r.restarts.Load() == 1 })
	if eventCount(r.c, EvNodeChanged, "params") != 1 {
		t.Fatal("нет события node-changed/params")
	}
	// ядро ещё то же (в тесте перезапуска нет), источник «мигнул» снова: в пределах окна второго перезапуска нет
	r.f.set("A", vlessSNI(1, "safari"), vlessLink(2))
	r.c.Refresh(context.Background(), "auto")
	time.Sleep(100 * time.Millisecond)
	if n := r.restarts.Load(); n != 1 {
		t.Fatalf("перезапусков %d: окно между перезапусками не соблюдено", n)
	}
	if !r.c.driftTimer.Load() {
		t.Fatal("повторная сверка после окна не запланирована")
	}
}

// После пересоздания ядра (новый Core на той же базе) отпечаток берётся из базы: расхождения нет, петли нет.
func TestNodeDriftNoLoopAfterRestart(t *testing.T) {
	dir := t.TempDir()
	r := newDriftRig(t, func(c *Config) { c.StateDir = dir })
	r.f.set("A", vlessLink(1))
	r.c.Refresh(context.Background(), "auto")
	id := idOf(t, vlessLink(1))
	r.c.Connect(id, "user")
	r.f.set("A", vlessSNI(1, "chrome"))
	r.c.Refresh(context.Background(), "auto")
	waitFor(t, "перезапуск", func() bool { return r.restarts.Load() == 1 })
	r.c.Close()
	c2, err := New(Config{StateDir: dir, AppPort: nextPort(), LogLevel: "error", Fetch: r.f.fetch,
		OnNodeChanged: func() { r.restarts.Add(1) }, TGProbe: func(context.Context, tgproxy.Proxy) tgproxy.Result { return tgproxy.Result{Class: "connect"} },
		Liveness: func(context.Context, *engine.Probe) prober.Result { return prober.Result{Level: 2, OK: true} }})
	if err != nil {
		t.Fatal(err)
	}
	if err := c2.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	c2.Refresh(context.Background(), "auto")
	if n := r.restarts.Load(); n != 1 {
		t.Fatalf("новое ядро снова просит перезапуск (%d)", n)
	}
}

func TestNodeGoneAnnouncedOnceAndConfirmedByProbe(t *testing.T) {
	r := newDriftRig(t, nil)
	r.f.set("A", vlessLink(1), vlessLink(2))
	r.c.Refresh(context.Background(), "auto")
	r.c.Connect(idOf(t, vlessLink(1)), "user")
	r.alive.Store(false)
	r.f.set("A", vlessLink(2))
	r.c.Refresh(context.Background(), "auto")
	if eventCount(r.c, EvNodeChanged, "gone") != 1 {
		t.Fatal("нет события о пропаже")
	}
	// пропавший узел мёртв: подтверждающие проверки ведут к обычной деградации
	waitFor(t, "деградация", func() bool { return r.c.Degraded() })
	if r.restarts.Load() != 0 {
		t.Fatal("пропажа не должна перезапускать ядро")
	}
	// повторное обновление: о пропаже второй раз не сообщаем
	r.c.Refresh(context.Background(), "auto")
	if eventCount(r.c, EvNodeChanged, "gone") != 1 {
		t.Fatal("о пропаже сообщено повторно")
	}
}

func TestNodeGoneButAliveStaysQuiet(t *testing.T) {
	r := newDriftRig(t, nil)
	r.f.set("A", vlessLink(1), vlessLink(2))
	r.c.Refresh(context.Background(), "auto")
	r.c.Connect(idOf(t, vlessLink(1)), "user")
	r.f.set("A", vlessLink(2))
	r.c.Refresh(context.Background(), "auto")
	waitFor(t, "проверка", func() bool { return r.probes.Load() >= 1 })
	time.Sleep(50 * time.Millisecond)
	if r.c.Degraded() {
		t.Fatal("рабочий узел объявлен деградировавшим только из-за пропажи из источника")
	}
	if sel, _ := r.c.st.Selection(store.ScopeActive); sel.By != "user" {
		t.Fatalf("выбор изменился: %+v", sel)
	}
}
