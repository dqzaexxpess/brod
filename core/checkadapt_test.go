package core

import (
	"sync/atomic"
	"testing"
	"time"

	"brod/prober"
	"brod/store"
)

func TestIsCDNAndWGClass(t *testing.T) {
	for cls, want := range map[string]bool{"vless/ws/tls": true, "trojan/grpc/tls": true, "vless/xhttp/tls": true, "vless/httpupgrade/tls": true,
		"vless/ws/none": false, "vless/tcp/reality": false, "vless/tcp/tls": false, "ss/tcp/none": false, "ws/tls": false} {
		if got := isCDNClass(cls); got != want {
			t.Errorf("%s: %v", cls, got)
		}
	}
	for cls, want := range map[string]bool{"wireguard/tcp/none": true, "awg/tcp/none": true, "vless/ws/tls": false, "wireguard": true} {
		if got := isWGClass(cls); got != want {
			t.Errorf("%s: %v", cls, got)
		}
	}
}

func TestMassTimeouts(t *testing.T) {
	if massTimeouts(29, 0, 29) || !massTimeouts(30, 0, 30) || !massTimeouts(100, 4, 85) || massTimeouts(100, 10, 85) || massTimeouts(100, 0, 70) {
		t.Fatal("пороги массовых таймаутов")
	}
}

func TestCheckAdaptiveSettingDefaultsOff(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	if c.adaptiveOn() {
		t.Fatal("по умолчанию режим выключен (как раньше)")
	}
	if checkAdaptiveSetting("maybe") == nil || checkAdaptiveSetting("auto") != nil || checkAdaptiveSetting("off") != nil {
		t.Fatal("проверка значения")
	}
	if s, _ := c.Settings(); s[SetCheckAdaptive] != CheckAdaptiveOff {
		t.Fatalf("умолчание в списке настроек: %q", s[SetCheckAdaptive])
	}
	// выключенный режим игнорирует даже выставленный признак
	c.massTimeoutUntil.Store(time.Now().Add(time.Hour).UnixNano())
	if c.adaptiveBoostOn(time.Now()) {
		t.Fatal("при off режим не действует")
	}
}

func TestEvaluateRoundAndTimeout(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	c.cfg.CheckTimeout = 20 * time.Second
	now := time.Now()
	if got := c.checkTimeoutNow(true); got != 20*time.Second {
		t.Fatalf("без массовых таймаутов таймаут прежний: %v", got)
	}
	// круг без вывода (мало проверенных): ничего не меняется
	if note := c.evaluateRound(CheckReport{Checked: 10, Fails: map[string]int{"timeout": 10}}, now); note != "" || c.massTimeoutUntil.Load() != 0 {
		t.Fatal("мало данных")
	}
	note := c.evaluateRound(CheckReport{Checked: 100, OK: 1, Fails: map[string]int{"timeout": 95}}, now)
	if note == "" || c.massTimeoutUntil.Load() <= now.UnixNano() {
		t.Fatalf("режим не включился: %q", note)
	}
	c.cfg.Now = func() time.Time { return now }
	if got := c.checkTimeoutNow(true); got != 10*time.Second {
		t.Fatalf("таймаут должен сократиться вдвое: %v", got)
	}
	if got := c.checkTimeoutNow(false); got != 20*time.Second {
		t.Fatalf("при выключенном режиме таймаут прежний: %v", got)
	}
	c.cfg.CheckTimeout = 8 * time.Second
	if got := c.checkTimeoutNow(true); got != adaptiveMinTO {
		t.Fatalf("нижний предел: %v", got)
	}
	c.cfg.CheckTimeout = 5 * time.Second // короче предела: не удлиняем
	if got := c.checkTimeoutNow(true); got != 5*time.Second {
		t.Fatalf("таймаут не должен расти: %v", got)
	}
	// нормальный круг возвращает прежний режим
	if note := c.evaluateRound(CheckReport{Checked: 100, OK: 40, Fails: map[string]int{"timeout": 20}}, now); note == "" || c.massTimeoutUntil.Load() != 0 {
		t.Fatalf("режим не снят: %q", note)
	}
}

func TestNoteRoundResultTurnsOnMidRound(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	var checked, ok, to atomic.Int64
	tmo := []prober.Result{{Level: 2, Class: prober.ClassTimeout}}
	for i := 0; i < massMinChecked-1; i++ {
		c.noteRoundResult(tmo, &checked, &ok, &to)
	}
	if c.massTimeoutUntil.Load() != 0 {
		t.Fatal("рано")
	}
	c.noteRoundResult([]prober.Result{{Level: 2, Class: prober.ClassCanceled}}, &checked, &ok, &to) // отменённые не считаются
	c.noteRoundResult(tmo, &checked, &ok, &to)
	if c.massTimeoutUntil.Load() == 0 {
		t.Fatal("режим не включился по ходу круга")
	}
}

// Узлы за CDN и с российскими адресами идут вперёд только при включённом режиме и действующих массовых таймаутах; IPv6 WG без IPv6 у хоста пропускаются.
func TestPickCandidatesAdaptiveAndIPv6(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	now := time.Now()
	listed := firstListedIP(t)
	mk := func(key, class, server string) store.NodeRec {
		return store.NodeRec{ID: store.NodeID(key), Class: class, Proto: "direct", Server: server, Port: 443, Opts: []byte(`{"type":"direct"}`)}
	}
	recs := []store.NodeRec{
		mk("a", "vless/tcp/reality", "192.0.2.10"), mk("b", "vless/tcp/reality", "192.0.2.11"),
		mk("cdn", "vless/ws/tls", "cdn.example.org"), mk("ru", "vless/tcp/reality", listed),
		mk("wg6", "wireguard/tcp/none", "2001:db8::1"), mk("wg4", "wireguard/tcp/none", "192.0.2.20"),
	}
	if err := c.st.UpsertNodes("src", 1, recs, now); err != nil {
		t.Fatal(err)
	}
	c.cfg.NetID = func() string { return "wifi:192.168.0.1" }
	ids := func(limit int) map[string]bool {
		got, err := c.pickCandidates("wifi:192.168.0.1", CheckOptions{Limit: limit}, now)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]bool{}
		for _, n := range got {
			m[n.ID] = true
		}
		return m
	}
	// IPv6 у хоста нет: WG с IPv6-адресом отбрасывается, WG с IPv4 остаётся
	old := hostIPv6
	defer func() { hostIPv6 = old }()
	hostIPv6 = func() bool { return false }
	all := ids(100)
	if all[recs[4].ID] || !all[recs[5].ID] || len(all) != 5 {
		t.Fatalf("без IPv6: %v", all)
	}
	hostIPv6 = func() bool { return true }
	if all = ids(100); !all[recs[4].ID] || len(all) != 6 {
		t.Fatalf("с IPv6 ничего не отбрасывается: %v", all)
	}
	// режим выключен, признак массовых таймаутов выставлен: порядок прежний (CDN и RU без добавок)
	c.massTimeoutUntil.Store(now.Add(time.Hour).UnixNano())
	base := ids(2)
	if base[recs[2].ID] && base[recs[3].ID] {
		t.Fatalf("при off CDN и RU не должны вылезать вперёд одновременно: %v", base)
	}
	if err := c.SetSetting(SetCheckAdaptive, CheckAdaptiveOn, "user"); err != nil {
		t.Fatal(err)
	}
	if top := ids(2); !top[recs[2].ID] || !top[recs[3].ID] {
		t.Fatalf("при auto и массовых таймаутах первыми CDN и RU: %v", top)
	}
	// признак истёк: прежний порядок
	c.massTimeoutUntil.Store(now.Add(-time.Hour).UnixNano())
	if top := ids(2); top[recs[2].ID] && top[recs[3].ID] {
		t.Fatalf("признак истёк, добавок быть не должно: %v", top)
	}
}

func TestWgNeedsV6(t *testing.T) {
	for _, c := range []struct {
		class, server string
		want          bool
	}{
		{"wireguard", "2606:4700:d1::1", true},
		{"wireguard", "[2606:4700:d1::1]", true},
		{"awg", "2001:db8::2", true},
		{"wireguard", "162.159.192.1", false},
		{"wireguard", "::ffff:1.2.3.4", false},
		{"wireguard", "engage.example.com", false},
		{"vless/tcp/tls", "2001:db8::2", false},
	} {
		if got := wgNeedsV6(c.class, c.server); got != c.want {
			t.Errorf("%s %s: %v, ждали %v", c.class, c.server, got, c.want)
		}
	}
}
