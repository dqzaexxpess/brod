package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"brod/engine"
	"brod/store"
)

func TestQUICOpenerShapeSettings(t *testing.T) {
	for key, ok := range map[string][]string{
		SetQUICOpenerCount: {"0", "1", "8"},
		SetQUICOpenerLen:   {"0", "32", "1200", "1472"},
		SetQUICOpenerTTL:   {"0", "1", "255"},
	} {
		for _, v := range ok {
			if err := settingRules[key](v); err != nil {
				t.Errorf("%s=%s отвергнуто: %v", key, v, err)
			}
		}
	}
	for key, bad := range map[string][]string{
		SetQUICOpenerCount: {"", "9", "-1", "x", "1.5"},
		SetQUICOpenerLen:   {"", "1", "31", "1473", "-5", "abc"},
		SetQUICOpenerTTL:   {"", "256", "-1", "x"},
	} {
		for _, v := range bad {
			if err := settingRules[key](v); !errors.Is(err, ErrInvalid) {
				t.Errorf("%s=%q должно быть отвергнуто: %v", key, v, err)
			}
		}
	}
}

// Три новые настройки видны в общем списке со значением 0, переживают пересоздание ядра и попадают в блок lx конфига, который принимает движок.
func TestQUICOpenerShapeSettingsReachConfig(t *testing.T) {
	dir := t.TempDir()
	c := newCore(t, dir)
	s, _ := c.Settings()
	for _, k := range []string{SetQUICOpenerCount, SetQUICOpenerLen, SetQUICOpenerTTL} {
		if s[k] != "0" {
			t.Fatalf("%s по умолчанию %q", k, s[k])
		}
	}
	vals, err := c.ApplyQUICVariant("on_v2:c3:l600:t4", "test")
	if err != nil || vals[SetQUICOpener] != "on_v2" || vals[SetQUICOpenerCount] != "3" || vals[SetQUICOpenerLen] != "600" || vals[SetQUICOpenerTTL] != "4" {
		t.Fatalf("%v %v", vals, err)
	}
	c.Close()
	c2 := newCore(t, dir)
	defer c2.Close()
	if c2.cfg.QUICOpener != "on_v2" || c2.cfg.QUICOpenerCount != 3 || c2.cfg.QUICOpenerLen != 600 || c2.cfg.QUICOpenerTTL != 4 {
		t.Fatalf("после пересоздания: %+v", c2.cfg)
	}
	raw, err := engineConfig(&c2.cfg, "u", "p", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.ValidateConfig(raw); err != nil {
		t.Fatalf("движок отклонил конфиг: %v", err)
	}
	if !strings.Contains(string(raw), `"decoy_count":3`) || !strings.Contains(string(raw), `"decoy_length":600`) || !strings.Contains(string(raw), `"decoy_ttl":4`) {
		t.Fatalf("форма приманки не дошла до конфига: %s", raw)
	}
	// возврат на off обнуляет форму
	c2.cfg.QUICOpener = "" // имитация чтения настроек при создании ядра
	if _, err := c2.ApplyQUICVariant("off", "test"); err != nil {
		t.Fatal(err)
	}
	s, _ = c2.Settings()
	if s[SetQUICOpener] != "off" || s[SetQUICOpenerCount] != "0" || s[SetQUICOpenerLen] != "0" || s[SetQUICOpenerTTL] != "0" {
		t.Fatalf("после off: %v", s)
	}
	if _, err := c2.ApplyQUICVariant("on_v2:c99", "test"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("плохой вариант: %v", err)
	}
	// длина у не-v2 режима не записывается (движок отверг бы блок)
	if v := QUICSettingsOf(engine.OpenerOptions{Mode: engine.OpenerOn, Length: 600}); v[SetQUICOpenerLen] != "0" {
		t.Fatalf("длина у on: %v", v)
	}
}

// Базовый конфиг временного движка при TUN: привязка к интерфейсу, локальный DNS, метка сокетов; движок конфиг принимает вместе с блоком lx.
func TestQUICTestBaseConfig(t *testing.T) {
	c := &Core{cfg: Config{TUN: TUNConfig{Enabled: true, Mode: ModeAll, LocalDNS: "192.0.2.53"}}}
	base := c.quicTestBase()
	route, _ := base["route"].(map[string]any)
	if route["auto_detect_interface"] != true || route["default_domain_resolver"] != "local" || base["dns"] == nil {
		t.Fatalf("база при TUN: %v", base)
	}
	for _, v := range engine.DefaultOpenerVariants() {
		raw, _ := json.Marshal(engine.OpenerTestConfig(base, v))
		if err := engine.ValidateConfig(raw); err != nil {
			t.Fatalf("%s: %v\n%s", v, err, raw)
		}
	}
	if b := (&Core{}).quicTestBase(); b["route"] != nil || b["dns"] != nil {
		t.Fatalf("без TUN база должна быть пустой: %v", b)
	}
}

func hy2Node(t *testing.T, c *Core, key string, server string, port int, extra string) string {
	t.Helper()
	id := store.NodeID(key)
	opts := fmt.Sprintf(`{"type":"hysteria2","server":%q,"server_port":%d,"password":"x"%s,"tls":{"enabled":true,"server_name":"example.com","insecure":true}}`, server, port, extra)
	err := c.st.UpsertNodes("src", time.Now().UnixNano(), []store.NodeRec{{
		ID: id, Class: "hysteria2/tcp/tls", Proto: "hysteria2", Server: server, Port: port, Opts: []byte(opts), Insecure: true,
	}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// fakeQUIC подменяет попытку: результат зависит только от варианта (и узла), порядок и число вызовов записываются.
type fakeQUIC struct {
	mu    sync.Mutex
	calls []string
	ok    func(v engine.OpenerOptions, n store.NodeRec) bool
}

func (f *fakeQUIC) attempt(_ context.Context, v engine.OpenerOptions, n store.NodeRec, _ time.Duration) QUICAttempt {
	f.mu.Lock()
	f.calls = append(f.calls, n.Server+"/"+v.String())
	f.mu.Unlock()
	if f.ok(v, n) {
		return QUICAttempt{OK: true, Ms: 120}
	}
	return QUICAttempt{Class: "timeout", Detail: "context deadline exceeded"}
}

func quicCore(t *testing.T, f *fakeQUIC) *Core {
	t.Helper()
	c, err := New(Config{StateDir: t.TempDir(), AppPort: nextPort(), LogLevel: "error", Manual: true, QUICAttempt: f.attempt})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func rowOf(t *testing.T, r QUICTestReport, variant string) QUICTestRow {
	t.Helper()
	for _, x := range r.Rows {
		if x.Variant == variant {
			return x
		}
	}
	t.Fatalf("варианта %s нет в таблице: %+v", variant, r.Rows)
	return QUICTestRow{}
}

// Сеть режет QUIC v1 по первым байтам: off и приманка в один байт не проходят, v2 проходит. Побеждает самый простой из рабочих вариантов.
func TestQUICTestPicksSimplestWorking(t *testing.T) {
	f := &fakeQUIC{ok: func(v engine.OpenerOptions, _ store.NodeRec) bool { return v.Mode == engine.OpenerOnV2 }}
	c := quicCore(t, f)
	hy2Node(t, c, "a", "a.example", 443, "")
	rep, err := c.QUICTest(context.Background(), QUICTestOptions{Repeats: 2})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Best != "on_v2" || rep.Settings[SetQUICOpener] != "on_v2" || rep.Settings[SetQUICOpenerCount] != "0" {
		t.Fatalf("лучший %q %v; %s", rep.Best, rep.Settings, rep.Verdict)
	}
	if r := rowOf(t, rep, "off"); r.Result != "fails" || r.Tries != 2 || r.Class != "timeout" {
		t.Fatalf("off: %+v", r)
	}
	if r := rowOf(t, rep, "on_v2:c3"); r.Result != "works" || r.OK != 2 || r.MedianMs != 120 || r.NodesOK != 1 {
		t.Fatalf("on_v2:c3: %+v", r)
	}
	if len(rep.Rows) != len(engine.DefaultOpenerVariants()) || len(f.calls) != 2*len(rep.Rows) {
		t.Fatalf("строк %d, вызовов %d", len(rep.Rows), len(f.calls))
	}
	if !strings.Contains(rep.Verdict, "on_v2") {
		t.Fatalf("итог: %s", rep.Verdict)
	}
}

// Если off проходит, Opener не нужен: применяется off, даже если приманки тоже проходят.
func TestQUICTestOffWorksNoOpenerNeeded(t *testing.T) {
	f := &fakeQUIC{ok: func(engine.OpenerOptions, store.NodeRec) bool { return true }}
	c := quicCore(t, f)
	hy2Node(t, c, "a", "a.example", 443, "")
	rep, err := c.QUICTest(context.Background(), QUICTestOptions{Repeats: 1})
	if err != nil || rep.Best != "off" || rep.Settings[SetQUICOpener] != "off" || !strings.Contains(rep.Verdict, "не нужен") {
		t.Fatalf("%+v %v", rep, err)
	}
}

// Помогает только приманка короче порога (600 байт): она и выбирается, и более ранняя из двух равных побеждает (без лишнего TTL).
func TestQUICTestShapeVariantWins(t *testing.T) {
	f := &fakeQUIC{ok: func(v engine.OpenerOptions, _ store.NodeRec) bool {
		return v.Mode == engine.OpenerOnV2 && v.Length == 600
	}}
	c := quicCore(t, f)
	hy2Node(t, c, "a", "a.example", 443, "")
	rep, err := c.QUICTest(context.Background(), QUICTestOptions{Repeats: 1, Variants: mustVariants(t, "off,on,on_v2,on_v2:l1000,on_v2:l600,on_v2:l600:t4")})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Best != "on_v2:l600" || rep.Settings[SetQUICOpenerLen] != "600" || rep.Settings[SetQUICOpenerTTL] != "0" {
		t.Fatalf("%q %v", rep.Best, rep.Settings)
	}
}

func mustVariants(t *testing.T, s string) []engine.OpenerOptions {
	t.Helper()
	v, err := engine.ParseOpenerVariants(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// Ничего не прошло: применять нечего, в итоге оговорка про недоступные узлы.
func TestQUICTestNothingWorks(t *testing.T) {
	f := &fakeQUIC{ok: func(engine.OpenerOptions, store.NodeRec) bool { return false }}
	c := quicCore(t, f)
	hy2Node(t, c, "a", "a.example", 443, "")
	rep, err := c.QUICTest(context.Background(), QUICTestOptions{Repeats: 1, Variants: mustVariants(t, "off,on_v2")})
	if err != nil || rep.Best != "" || rep.Settings != nil || len(rep.Notes) == 0 || !strings.Contains(rep.Verdict, "Ни один") {
		t.Fatalf("%+v %v", rep, err)
	}
}

// Нестабильный вариант: из двух попыток прошла одна; побеждает вариант с большей долей, а не первый успешный.
func TestQUICTestPrefersHigherRatio(t *testing.T) {
	n := 0
	var mu sync.Mutex
	f := &fakeQUIC{}
	f.ok = func(v engine.OpenerOptions, _ store.NodeRec) bool {
		mu.Lock()
		defer mu.Unlock()
		switch v.String() {
		case "on":
			n++
			return n == 1 // первая попытка проходит, вторая нет
		case "on_v2:c2":
			return true
		}
		return false
	}
	c := quicCore(t, f)
	hy2Node(t, c, "a", "a.example", 443, "")
	rep, err := c.QUICTest(context.Background(), QUICTestOptions{Repeats: 2, Variants: mustVariants(t, "off,on,on_v2:c2")})
	if err != nil || rep.Best != "on_v2:c2" {
		t.Fatalf("%q %v", rep.Best, err)
	}
	if r := rowOf(t, rep, "on"); r.Result != "partial" || r.OK != 1 {
		t.Fatalf("on: %+v", r)
	}
}

// Несколько узлов: считаются по каждому; узлы одного сервера не повторяются; Salamander и чужие протоколы не берутся; указанный узел проверяется.
func TestQUICTestNodeSelection(t *testing.T) {
	f := &fakeQUIC{ok: func(v engine.OpenerOptions, n store.NodeRec) bool {
		return v.Mode == engine.OpenerOnV2 && n.Server != "b.example" // у узла b приманка не помогает
	}}
	c := quicCore(t, f)
	a := hy2Node(t, c, "a", "a.example", 443, "")
	b := hy2Node(t, c, "b", "b.example", 443, "")
	hy2Node(t, c, "a2", "a.example", 8443, "")                                             // тот же сервер
	hy2Node(t, c, "sal", "s.example", 443, `,"obfs":{"type":"salamander","password":"o"}`) // Salamander: Opener ничего не меняет
	addNode(t, c, "plain")                                                                 // direct
	rep, err := c.QUICTest(context.Background(), QUICTestOptions{Repeats: 1, Variants: mustVariants(t, "off,on_v2"), MaxNodes: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Nodes) != 2 {
		t.Fatalf("узлов %d: %+v", len(rep.Nodes), rep.Nodes)
	}
	if r := rowOf(t, rep, "on_v2"); r.Nodes != 2 || r.NodesOK != 1 || r.Result != "partial" {
		t.Fatalf("on_v2: %+v", r)
	}
	found := false
	for _, n := range rep.Notes {
		found = found || strings.Contains(n, "узлы ведут себя по-разному")
	}
	if !found {
		t.Fatalf("нет замечания про расхождение узлов: %v", rep.Notes)
	}
	// указанный узел
	rep, err = c.QUICTest(context.Background(), QUICTestOptions{Node: a[:10], Repeats: 1, Variants: mustVariants(t, "on_v2")})
	if err != nil || len(rep.Nodes) != 1 || rep.Nodes[0].ID != a || rep.Best != "on_v2" {
		t.Fatalf("%+v %v", rep, err)
	}
	_ = b
	// неподходящие указанные узлы
	if _, err := c.QUICTest(context.Background(), QUICTestOptions{Node: store.NodeID("sal")[:10]}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Salamander: %v", err)
	}
	if _, err := c.QUICTest(context.Background(), QUICTestOptions{Node: store.NodeID("plain")[:10]}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("direct: %v", err)
	}
}

func TestQUICTestNoNodesAndBadOptions(t *testing.T) {
	f := &fakeQUIC{ok: func(engine.OpenerOptions, store.NodeRec) bool { return true }}
	c := quicCore(t, f)
	addNode(t, c, "plain")
	if _, err := c.QUICTest(context.Background(), QUICTestOptions{}); !errors.Is(err, ErrNoNode) {
		t.Fatalf("без узлов: %v", err)
	}
	hy2Node(t, c, "a", "a.example", 443, "")
	for name, o := range map[string]QUICTestOptions{
		"повторы":  {Repeats: 6},
		"таймаут":  {Timeout: time.Second},
		"таймаут2": {Timeout: time.Minute},
	} {
		if _, err := c.QUICTest(context.Background(), o); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Второй замер во время первого — ErrBusy; отмена контекста возвращает ошибку без итогов.
func TestQUICTestBusyAndCancel(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	c, err := New(Config{StateDir: t.TempDir(), AppPort: nextPort(), LogLevel: "error", Manual: true,
		QUICAttempt: func(ctx context.Context, _ engine.OpenerOptions, _ store.NodeRec, _ time.Duration) QUICAttempt {
			once.Do(func() { close(started) })
			select {
			case <-release:
			case <-ctx.Done():
			}
			return QUICAttempt{}
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	hy2Node(t, c, "a", "a.example", 443, "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := c.QUICTest(ctx, QUICTestOptions{Repeats: 1}); done <- err }()
	<-started
	if _, err := c.QUICTest(context.Background(), QUICTestOptions{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("второй замер: %v", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("после отмены: %v", err)
	}
	close(release)
	// после завершения замер снова доступен
	if _, err := c.QUICTest(context.Background(), QUICTestOptions{Repeats: 1, Variants: mustVariants(t, "off")}); err != nil {
		t.Fatalf("после отмены: %v", err)
	}
}

// Полный путь без подмены: временный движок, узел hysteria2 на молчащий UDP-порт. Все варианты проваливаются по таймауту, но приманки
// доходят до сети в нужном виде (число и длина), а работающее ядро в это время не затронуто.
func TestQUICTestRealEngineSendsDecoys(t *testing.T) {
	ln, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var mu sync.Mutex
	var sizes []int
	go func() {
		buf := make([]byte, 2048)
		for {
			n, _, err := ln.ReadFrom(buf)
			if err != nil {
				return
			}
			mu.Lock()
			sizes = append(sizes, n)
			mu.Unlock()
		}
	}()
	c := newCore(t, t.TempDir())
	defer c.Close()
	hy2Node(t, c, "a", "127.0.0.1", ln.LocalAddr().(*net.UDPAddr).Port, "")
	rep, err := c.QUICTest(context.Background(), QUICTestOptions{Repeats: 1, Timeout: 2 * time.Second, Variants: mustVariants(t, "on_v2:c2:l700")})
	if err != nil {
		t.Fatal(err)
	}
	if r := rowOf(t, rep, "on_v2:c2:l700"); r.Result != "fails" || r.Tries != 1 {
		t.Fatalf("%+v", r)
	}
	if rep.Best != "" {
		t.Fatalf("выбран %q при полном провале", rep.Best)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sizes) < 3 || sizes[0] != 700 || sizes[1] != 700 || sizes[2] < 1200 {
		t.Fatalf("на сеть ушло: %v (ожидалось две приманки по 700 байт, затем Initial)", sizes)
	}
}
