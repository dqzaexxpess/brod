package core

import (
	"context"
	"strings"
	"testing"

	"brod/prober"
)

func pickCore(t *testing.T, ok map[WarpProfile]int64) *Core {
	t.Helper()
	c, _ := scanCore(t, func(p WarpProfile) prober.Result {
		if ms, good := ok[p]; good {
			return prober.Result{OK: true, LatencyMs: ms}
		}
		return prober.Result{Class: prober.ClassTimeout}
	})
	c.warpAcc = fakeWarp()
	return c
}

// Лучший по устойчивости и задержке идёт в .conf первым, даже если это quic; таблица упорядочена, пояснение про фиксированный пакет.
func TestWarpPickBestGoesToConf(t *testing.T) {
	dns := WarpProfile{Endpoint: "162.159.192.1", Port: 4500, Mask: "dns"}
	quic := WarpProfile{Endpoint: "188.114.97.9", Port: 987, Mask: "quic"}
	c := pickCore(t, map[WarpProfile]int64{dns: 300, quic: 120})
	got, err := c.WarpPick(context.Background(), WarpPickOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Ranked) != 2 || got.Ranked[0].Profile != quic || got.Ranked[1].Profile != dns {
		t.Fatalf("ранг: %+v", got.Ranked)
	}
	if got.Best == nil || got.Best.Profile != quic {
		t.Fatalf("лучший: %+v", got.Best)
	}
	if !strings.Contains(got.Conf, "Endpoint = 188.114.97.9:987") || !strings.Contains(got.Conf, "I1 = <b 0x") || !strings.Contains(got.Conf, "PrivateKey = "+fakeWarp().PrivateKey) {
		t.Fatalf("профиль:\n%s", got.Conf)
	}
	if !strings.Contains(got.Note, "quic") || got.Tried == 0 {
		t.Fatalf("пояснение %q, проверено %d", got.Note, got.Tried)
	}
	// Top ограничивает таблицу, но не выбор
	one, err := c.WarpPick(context.Background(), WarpPickOptions{Top: 1})
	if err != nil || len(one.Ranked) != 1 || one.Best == nil || one.Best.Profile != quic {
		t.Fatalf("top=1: %v %+v", err, one)
	}
}

// dns выдаётся с именем из настройки подбора (WarpMaskHost) и с тем же адресом и портом, что прошёл проверку.
func TestWarpPickDNSUsesMaskHost(t *testing.T) {
	dns := WarpProfile{Endpoint: "162.159.192.1", Port: 4500, Mask: "dns"}
	c := pickCore(t, map[WarpProfile]int64{dns: 300})
	c.cfg.WarpMaskHost = "ya.ru"
	got, err := c.WarpPick(context.Background(), WarpPickOptions{})
	if err != nil || got.Best == nil || got.Best.Profile != dns {
		t.Fatalf("%v %+v", err, got)
	}
	if !strings.Contains(got.Conf, "Endpoint = 162.159.192.1:4500") || !strings.Contains(got.Conf, "I1 = <b 0x") || got.Note != "" {
		t.Fatalf("профиль:\n%s\nпояснение %q", got.Conf, got.Note)
	}
}

// Обычный WireGuard (none) выдаётся без I1; подбор не меняет настройки Brod и не запоминает профиль сети.
func TestWarpPickNoneAndNoSideEffects(t *testing.T) {
	none := WarpProfile{Endpoint: "188.114.96.74", Port: 2408, Mask: "none"}
	c := pickCore(t, map[WarpProfile]int64{none: 250})
	got, err := c.WarpPick(context.Background(), WarpPickOptions{Top: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got.Best == nil || got.Best.Profile != none || !strings.Contains(got.Conf, "Endpoint = 188.114.96.74:2408") || strings.Contains(got.Conf, "I1 =") {
		t.Fatalf("none: %+v\n%s", got.Best, got.Conf)
	}
	if v, _, _ := c.st.Setting(SetWarpEndpoint); v != "" {
		t.Fatalf("подбор записал настройку endpoint: %q", v)
	}
	if _, ok := c.RememberedWarpProfile(); ok {
		t.Fatal("подбор запомнил профиль сети")
	}
}

// Никто не ответил: пустой список, пояснение, файла нет.
func TestWarpPickNobodyAnswers(t *testing.T) {
	got, err := pickCore(t, nil).WarpPick(context.Background(), WarpPickOptions{})
	if err != nil || len(got.Ranked) != 0 || got.Conf != "" || got.Best != nil || got.Note == "" {
		t.Fatalf("никто не ответил: %v %+v", err, got)
	}
}
