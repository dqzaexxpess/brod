package core

import (
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"

	"brod/store"
)

// Трафик по программам (как «статистика по процессам» в других клиентах). Только локально, у владельца: данные лежат в базе демона,
// никуда не отправляются и не попадают ни в отчёт, ни в резервную копию. По умолчанию выключено.
//
// Настройка stats.apps намеренно не входит в settingRules: из-за этого её нет в общем списке настроек, в копии и в отчёте; управляется
// отдельными методами (StatsAppsEnabled, SetStatsApps).

// SetStatsApps — учёт трафика по программам (0 или 1; по умолчанию 0).
const SetStatsApps = "stats.apps"

// AppStatsKeepDays — сколько дней хранится статистика по программам.
const AppStatsKeepDays = 30

// AppUnknown — подпись у соединений, чей процесс движок не определил (в базе хранится пустой строкой).
const AppUnknown = ""

// connSnap — снимок соединения для учёта: идентификатор, программа, счётчики.
type connSnap struct {
	ID       string
	App      string
	Up, Down int64
}

// appAcc считает приращения трафика по программам из снимков соединений. Первый вызов только запоминает текущие счётчики: байты,
// накопленные до включения учёта, не относятся к статистике.
type appAcc struct {
	mu       sync.Mutex
	primed   bool
	open     map[string]connSnap // что уже учтено по открытым соединениям
	done     map[string]struct{} // закрытые соединения, уже учтённые целиком
	pend     map[string][2]int64 // приращения по программам, ещё не записанные в базу
	day      string
	flushAt  time.Time
	flushing bool
	pruneDay string
}

func (a *appAcc) reset() {
	a.primed, a.open, a.done, a.pend = false, nil, nil, nil
}

// observe принимает открытые и недавно закрытые соединения (у закрытых — итоговые счётчики).
func (a *appAcc) observe(open, closed []connSnap) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pend == nil {
		a.pend = map[string][2]int64{}
	}
	add := func(app string, up, dn int64) {
		if up <= 0 && dn <= 0 {
			return
		}
		v := a.pend[app]
		a.pend[app] = [2]int64{v[0] + max(up, 0), v[1] + max(dn, 0)}
	}
	if !a.primed {
		a.open, a.done = map[string]connSnap{}, map[string]struct{}{}
		for _, s := range open {
			a.open[s.ID] = s
		}
		for _, s := range closed {
			a.done[s.ID] = struct{}{}
		}
		a.primed = true
		return
	}
	now := make(map[string]connSnap, len(open))
	for _, s := range open {
		now[s.ID] = s
		prev := a.open[s.ID] // новое соединение: prev нулевой, учитывается всё
		add(s.App, s.Up-prev.Up, s.Down-prev.Down)
	}
	for _, s := range closed {
		if _, ok := a.done[s.ID]; ok {
			continue
		}
		prev := a.open[s.ID]
		add(s.App, s.Up-prev.Up, s.Down-prev.Down)
		a.done[s.ID] = struct{}{}
	}
	// закрытое соединение, которого уже нет и в списке закрытых (вытеснено из учёта движка): его хвост потерян, но запись открытых чиста
	a.open = now
	if len(a.done) > 5000 {
		a.done = map[string]struct{}{}
		for _, s := range closed {
			a.done[s.ID] = struct{}{}
		}
	}
}

func processName(o *adapter.ConnectionOwner) string {
	if o == nil || o.ProcessPath == "" {
		return AppUnknown
	}
	return filepath.Base(o.ProcessPath)
}

// StatsAppsEnabled — включён ли учёт трафика по программам.
func (c *Core) StatsAppsEnabled() bool {
	v, ok, _ := c.st.Setting(SetStatsApps)
	return ok && v == "1"
}

// SetStatsApps включает или выключает учёт. Накопленное при выключении не удаляется (для этого ClearAppTraffic).
func (c *Core) SetStatsApps(on bool, initiator string) error {
	v := "0"
	if on {
		v = "1"
	}
	if err := c.st.SetSetting(SetStatsApps, v); err != nil {
		return err
	}
	if !on {
		c.flushAppTraffic()
		c.appStats.mu.Lock()
		c.appStats.reset()
		c.appStats.mu.Unlock()
	}
	c.bus.Publish(store.Event{Kind: EvSetting, Initiator: initiator, Detail: SetStatsApps + "=" + v})
	return nil
}

func (c *Core) appSnaps() (open, closed []connSnap) {
	for _, m := range c.traffic.Connections() {
		open = append(open, connSnap{m.ID.String(), processName(m.Metadata.ProcessInfo), m.Upload.Load(), m.Download.Load()})
	}
	for _, m := range c.traffic.ClosedConnections() {
		closed = append(closed, connSnap{m.ID.String(), processName(m.Metadata.ProcessInfo), m.Upload.Load(), m.Download.Load()})
	}
	return
}

// appTrafficTick вызывается раз в секунду из цикла traffic. Выключенный учёт ничего не читает.
func (c *Core) appTrafficTick(now time.Time) {
	if !c.StatsAppsEnabled() {
		return
	}
	open, closed := c.appSnaps()
	c.appTrafficObserve(now, open, closed)
}

func (c *Core) appTrafficObserve(now time.Time, open, closed []connSnap) {
	a := &c.appStats
	a.observe(open, closed)
	a.mu.Lock()
	day := now.Format("2006-01-02")
	due := a.day != "" && (a.day != day || now.Sub(a.flushAt) >= trafficFlushEvery)
	fday := a.day
	if a.day == "" || due {
		a.day, a.flushAt = day, now
	}
	if !due || a.flushing || len(a.pend) == 0 {
		a.mu.Unlock()
		return
	}
	pend := a.pend
	a.pend = map[string][2]int64{}
	a.flushing = true
	prune := a.pruneDay != day
	a.pruneDay = day
	a.mu.Unlock()
	go func() {
		err := c.writeAppTraffic(fday, pend)
		if prune {
			_ = c.st.PruneAppTraffic(now.AddDate(0, 0, -AppStatsKeepDays))
		}
		a.mu.Lock()
		a.flushing = false
		if err != nil && a.pend != nil { // не записалось: вернуть в накопленное
			for k, v := range pend {
				o := a.pend[k]
				a.pend[k] = [2]int64{o[0] + v[0], o[1] + v[1]}
			}
		}
		a.mu.Unlock()
	}()
}

func (c *Core) writeAppTraffic(day string, add map[string][2]int64) error {
	if c.appTrafficAdd != nil {
		return c.appTrafficAdd(day, add)
	}
	return c.st.AddAppTraffic(day, add)
}

// flushAppTraffic сбрасывает накопленное в базу (перед чтением и при остановке).
func (c *Core) flushAppTraffic() {
	a := &c.appStats
	a.mu.Lock()
	pend, day := a.pend, a.day
	a.pend = nil
	a.mu.Unlock()
	if day != "" && len(pend) > 0 {
		_ = c.writeAppTraffic(day, pend)
	}
}

// AppTrafficReport — статистика по программам: сегодня и за последние days дней (включая сегодня).
type AppTrafficReport struct {
	Enabled  bool
	KeepDays int
	Days     int
	Today    []store.AppTraffic
	Range    []store.AppTraffic
}

// AppTraffic возвращает топ программ за сегодня и за days дней (1..AppStatsKeepDays, по умолчанию 7), не больше limit строк в каждом.
func (c *Core) AppTraffic(days, limit int) (AppTrafficReport, error) {
	if days <= 0 || days > AppStatsKeepDays {
		days = 7
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	c.flushAppTraffic()
	r := AppTrafficReport{Enabled: c.StatsAppsEnabled(), KeepDays: AppStatsKeepDays, Days: days}
	now := c.cfg.Now()
	var err error
	if r.Today, err = c.st.AppTrafficSince(now.Format("2006-01-02"), limit); err != nil {
		return r, err
	}
	if r.Range, err = c.st.AppTrafficSince(now.AddDate(0, 0, -(days-1)).Format("2006-01-02"), limit); err != nil {
		return r, err
	}
	return r, nil
}

// ClearAppTraffic удаляет всю статистику по программам (и то, что ещё не записано).
func (c *Core) ClearAppTraffic() error {
	a := &c.appStats
	a.mu.Lock()
	a.pend = nil
	a.mu.Unlock()
	if err := c.st.ClearAppTraffic(); err != nil {
		return fmt.Errorf("очистка статистики: %w", err)
	}
	return nil
}
