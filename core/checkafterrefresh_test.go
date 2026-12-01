package core

import (
	"context"
	"testing"

	"brod/aggregator"
)

func TestCheckAfterRefreshSetting(t *testing.T) {
	c := startCore(t, t.TempDir())
	if s, _ := c.Settings(); s[SetCheckAfterRefresh] != CheckAfterRefreshAuto {
		t.Fatalf("умолчание: %q", s[SetCheckAfterRefresh])
	}
	if err := c.SetSetting(SetCheckAfterRefresh, "иногда", "user"); err == nil {
		t.Fatal("значение не проверяется")
	}
	for _, tc := range []struct {
		val, who string
		want     bool
	}{
		{"", "auto", true}, {"", "user", false}, // как было до настройки: плановое обновление просит круг, ручное нет
		{CheckAfterRefreshAuto, "auto", true}, {CheckAfterRefreshAuto, "user", false}, {CheckAfterRefreshAuto, "api:app", false},
		{CheckAfterRefreshAll, "auto", true}, {CheckAfterRefreshAll, "user", true}, {CheckAfterRefreshAll, "api:app", true},
		{CheckAfterRefreshOff, "auto", false}, {CheckAfterRefreshOff, "user", false},
	} {
		if tc.val != "" {
			if err := c.SetSetting(SetCheckAfterRefresh, tc.val, "user"); err != nil {
				t.Fatal(err)
			}
		}
		if got := c.checkAfterRefresh(tc.who); got != tc.want {
			t.Errorf("%q/%s: %v, ждали %v", tc.val, tc.who, got, tc.want)
		}
	}
}

// Ручное обновление просит круг проверок только при check.after_refresh=all; плановое обновление просит его в refreshLoop.
func TestManualRefreshKicksCheckOnlyWhenAll(t *testing.T) {
	f := newFeed()
	f.set("A", vlessLink(1))
	// Manual: фоновых заданий нет, очередь запросов круга никто не разбирает
	c, err := New(Config{StateDir: t.TempDir(), AppPort: nextPort(), LogLevel: "error", Manual: true, Fetch: f.fetch,
		SeedSources: []aggregator.Source{{Name: "A", URL: "http://A.invalid/", Priority: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.kick = make(chan struct{}, 1)
	drained := func() bool {
		select {
		case <-c.kick:
			return true
		default:
			return false
		}
	}
	refresh := func() {
		if _, err := c.Refresh(context.Background(), "user"); err != nil {
			t.Fatal(err)
		}
	}
	refresh()
	if drained() {
		t.Fatal("по умолчанию ручное обновление не должно запускать круг")
	}
	_ = c.SetSetting(SetCheckAfterRefresh, CheckAfterRefreshAll, "user")
	refresh()
	if !drained() {
		t.Fatal("check.after_refresh=all: круг не запрошен")
	}
	_ = c.SetSetting(SetCheckAfterRefresh, CheckAfterRefreshOff, "user")
	refresh()
	if drained() {
		t.Fatal("off: круг запрошен")
	}
}
