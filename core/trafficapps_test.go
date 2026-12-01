package core

import (
	"testing"
	"time"
)

func TestAppAccDeltas(t *testing.T) {
	var a appAcc
	// первый вызов только запоминает: байты до включения не считаются
	a.observe([]connSnap{{"1", "chrome", 100, 1000}}, []connSnap{{"0", "old", 5, 5}})
	if len(a.pend) != 0 {
		t.Fatalf("первый снимок учтён: %v", a.pend)
	}
	a.observe([]connSnap{{"1", "chrome", 150, 1500}, {"2", "curl", 10, 20}}, []connSnap{{"0", "old", 5, 5}})
	if g := a.pend["chrome"]; g != [2]int64{50, 500} {
		t.Fatalf("chrome: %v", g)
	}
	if g := a.pend["curl"]; g != [2]int64{10, 20} {
		t.Fatalf("curl: %v", g)
	}
	if _, ok := a.pend["old"]; ok {
		t.Fatal("закрытое до включения учтено")
	}
	// соединение 1 закрылось с итогом 200/2000; 2 живёт; 3 открылось и закрылось между отсчётами
	a.observe([]connSnap{{"2", "curl", 10, 20}}, []connSnap{{"1", "chrome", 200, 2000}, {"3", "", 7, 9}, {"0", "old", 5, 5}})
	if g := a.pend["chrome"]; g != [2]int64{100, 1000} {
		t.Fatalf("chrome после закрытия: %v", g)
	}
	if g := a.pend[AppUnknown]; g != [2]int64{7, 9} {
		t.Fatalf("неизвестный: %v", g)
	}
	// повторный снимок тех же закрытых ничего не добавляет
	a.observe([]connSnap{{"2", "curl", 10, 20}}, []connSnap{{"1", "chrome", 200, 2000}, {"3", "", 7, 9}})
	if g := a.pend["chrome"]; g != [2]int64{100, 1000} {
		t.Fatalf("двойной учёт: %v", g)
	}
}

func TestAppTrafficFlushAndRange(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	if c.StatsAppsEnabled() {
		t.Fatal("по умолчанию учёт должен быть выключен")
	}
	if st, _ := c.Settings(); st[SetStatsApps] != "" {
		t.Fatal("настройка не должна светиться в общем списке")
	}
	if b, err := c.ExportBackup(); err != nil {
		t.Fatal(err)
	} else if _, ok := b.Settings[SetStatsApps]; ok {
		t.Fatal("настройка попала в копию")
	}
	if err := c.SetSetting(SetStatsApps, "1", "t"); err == nil {
		t.Fatal("общий путь настроек не должен принимать stats.apps")
	}
	if err := c.SetStatsApps(true, "t"); err != nil {
		t.Fatal(err)
	}
	if !c.StatsAppsEnabled() {
		t.Fatal("не включилось")
	}
	now := time.Now()
	old := trafficFlushEvery
	trafficFlushEvery = time.Millisecond
	defer func() { trafficFlushEvery = old }()
	c.appTrafficObserve(now, nil, nil) // первичный
	c.appTrafficObserve(now.Add(time.Second), []connSnap{{"1", "firefox", 10, 90}}, nil)
	c.appTrafficObserve(now.Add(2*time.Second), []connSnap{{"1", "firefox", 20, 190}}, nil)
	// старые дни: 3 дня назад и 40 дней назад
	if err := c.st.AddAppTraffic(now.AddDate(0, 0, -3).Format("2006-01-02"), map[string][2]int64{"firefox": {1, 1}, "git": {500, 0}}); err != nil {
		t.Fatal(err)
	}
	if err := c.st.AddAppTraffic(now.AddDate(0, 0, -40).Format("2006-01-02"), map[string][2]int64{"ancient": {9, 9}}); err != nil {
		t.Fatal(err)
	}
	rep, err := c.AppTraffic(7, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Enabled || len(rep.Today) != 1 || rep.Today[0].App != "firefox" || rep.Today[0].Up != 20 || rep.Today[0].Down != 190 {
		t.Fatalf("сегодня: %+v", rep.Today)
	}
	if len(rep.Range) != 2 || rep.Range[0].App != "git" || rep.Range[1].App != "firefox" || rep.Range[1].Up != 21 {
		t.Fatalf("за 7 дней: %+v", rep.Range)
	}
	// срок хранения
	if err := c.st.PruneAppTraffic(now.AddDate(0, 0, -AppStatsKeepDays)); err != nil {
		t.Fatal(err)
	}
	if rep, _ = c.AppTraffic(30, 10); len(rep.Range) != 2 {
		t.Fatalf("после очистки по сроку: %+v", rep.Range)
	}
	if err := c.ClearAppTraffic(); err != nil {
		t.Fatal(err)
	}
	if rep, _ = c.AppTraffic(30, 10); len(rep.Range) != 0 || len(rep.Today) != 0 {
		t.Fatalf("после очистки: %+v", rep)
	}
}
