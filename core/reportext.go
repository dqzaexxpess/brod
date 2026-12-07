package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"brod/prober"
	"brod/store"
)

// Расширенная часть отчёта: всё, что нужно для разбора проблемы без вопросов пользователю (состояние ядра, WARP, настройки, правила,
// последние события и хвост журнала демона (brodd.log; на Android журнал ядра core.log и engine.log приложение добавляет к отчёту само)). Адреса, имена узлов и секреты сюда не попадают: тексты проходят reportMask, настройки с адресами заменены пометкой.

// ReportExt — дополнительные разделы отчёта.
type ReportExt struct {
	Runtime   ReportRuntime     `json:"runtime"`
	Active    ReportActive      `json:"active"`
	WarpExt   ReportWarpExt     `json:"warp_ext"`
	Routing   ReportRouting     `json:"routing"`
	Targets   []string          `json:"targets,omitempty"`
	Settings  map[string]string `json:"settings_all"`
	Countries []ReportCountry   `json:"countries_top,omitempty"`
	Events    []string          `json:"events,omitempty"`
	Log       []string          `json:"log_tail,omitempty"`
}

type ReportRuntime struct {
	Go         string `json:"go"`
	CPUs       int    `json:"cpus"`
	Goroutines int    `json:"goroutines"`
	HeapMB     int    `json:"heap_mb"`
	SysMB      int    `json:"sys_mb"`
	UptimeMin  int    `json:"uptime_min"`
	TZ         string `json:"tz"`
	DBMB       int    `json:"db_mb"`
	Manual     bool   `json:"manual"` // демон запущен без автозапуска задач (тестовый режим)
	NetMode    string `json:"net_mode,omitempty"`
}

type ReportActive struct {
	Proto    string `json:"proto,omitempty"`
	Class    string `json:"class,omitempty"`
	Country  string `json:"country,omitempty"`
	By       string `json:"by,omitempty"`
	SinceMin int    `json:"since_min"`
	Total    int    `json:"nodes_total"`
	Present  int    `json:"nodes_present"`
	Warp     bool   `json:"is_warp"`
	Direct   bool   `json:"is_direct"`
}

type ReportWarpExt struct {
	Transport      string `json:"transport,omitempty"`
	Auto           bool   `json:"auto"`
	AutoOffByMode  bool   `json:"auto_off_by_mode"`
	ProfileSource  string `json:"profile_source,omitempty"`
	AutoProfile    bool   `json:"auto_profile"`
	Scanning       bool   `json:"scanning"`
	OwnAWG         bool   `json:"own_awg"`
	DownMin        int    `json:"down_min"`
	MemoOKAgoMin   int    `json:"memo_ok_ago_min"`   // -1 — не было
	MemoDownAgoMin int    `json:"memo_down_ago_min"` // -1 — не было
	NetsRemembered int    `json:"nets_remembered"`   // сетей с запомненным профилем
	NetsTried      int    `json:"nets_tried"`        // сетей, где уже запускался подбор
	TriedAgoMin    int    `json:"tried_ago_min"`     // для текущей сети; -1 — не запускался
	NetRestartAgo  int    `json:"net_restart_ago_min"`
	CoreAgeSec     int    `json:"core_age_sec"`
}

type ReportRouting struct {
	Rules    int            `json:"rules"`
	Enabled  int            `json:"enabled"`
	ByAction map[string]int `json:"by_action,omitempty"`
	Desync   map[string]int `json:"desync,omitempty"` // профиль → правил
	TLSFrag  int            `json:"tls_fragment"`
	TLSSpoof int            `json:"tls_spoof"`
	WithVia  int            `json:"with_via"`
	Mode     string         `json:"mode,omitempty"`
}

type ReportCountry struct {
	Country string `json:"country"`
	Nodes   int    `json:"nodes"`
	Alive   int    `json:"alive"` // с успехом L2 в текущей сети за последние AltFresh
}

// settings, значения которых содержат адреса или имена: в отчёте только факт «задано».
var reportSecretSettings = map[string]bool{SetDNSServers: true, SetUpdateURL: true, "tun.apps": true, "warp.reg_hosts": true, "desync.probe_domains": true,
	SetWarpEndpoint: false}

func minutesAgo(t time.Time) int {
	if t.IsZero() {
		return -1
	}
	return int(time.Since(t).Minutes())
}

// reportExt собирает расширенную часть; каждый раздел независим, сбой одного не мешает остальным.
func (c *Core) reportExt(ctx context.Context, r *Report) {
	x := &ReportExt{Settings: map[string]string{}}
	r.Ext = x

	// процесс и хост
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	zone, _ := time.Now().Zone()
	x.Runtime = ReportRuntime{Go: runtime.Version(), CPUs: runtime.NumCPU(), Goroutines: runtime.NumGoroutine(), HeapMB: int(ms.HeapAlloc >> 20), SysMB: int(ms.Sys >> 20),
		UptimeMin: int(time.Since(c.startedAt).Minutes()), TZ: zone, Manual: c.cfg.Manual, NetMode: c.NetMode()}
	if fi, err := os.Stat(filepath.Join(c.cfg.StateDir, "state.db")); err == nil {
		x.Runtime.DBMB = int(fi.Size() >> 20)
	}

	// активный узел (без адреса: протокол, класс, страна выхода)
	if st, err := c.Status(); err == nil {
		x.Active.Total, x.Active.Present = st.Nodes, st.Present
		x.Active.By = st.ActiveBy
		if !st.ActiveSince.IsZero() {
			x.Active.SinceMin = int(time.Since(st.ActiveSince).Minutes())
		}
		if st.Active != nil {
			x.Active.Proto, x.Active.Class = st.Active.Proto, st.Active.Class
			x.Active.Warp = st.Active.ID == store.SelWarp
			x.Active.Direct = st.Active.ID == store.SelDirect
			if !x.Active.Warp && !x.Active.Direct {
				x.Active.Country = c.st.ExitCountry(st.Active.ID)
			}
		}
	} else {
		r.Partial = append(r.Partial, "состояние ядра: "+reportMask(err.Error(), nil))
	}

	// все настройки (с пометками вместо адресов)
	if all, err := c.Settings(); err == nil {
		for k, v := range all {
			if reportSecretSettings[k] && v != "" {
				v = "<задано>"
			}
			x.Settings[k] = v
		}
	}

	// WARP подробно
	ws := c.WarpState()
	w := ReportWarpExt{Transport: ws.Transport, Auto: ws.Auto, AutoProfile: ws.AutoProfile, Scanning: ws.Scanning, OwnAWG: len(ws.OwnAWG) > 0, DownMin: c.warpDownMinutes(),
		CoreAgeSec: int(time.Since(c.startedAt).Seconds()), MemoOKAgoMin: -1, MemoDownAgoMin: -1, TriedAgoMin: -1, NetRestartAgo: -1}
	if v, _, _ := c.st.Setting(SetWarpAutoOffByMode); v == "1" {
		w.AutoOffByMode = true
	}
	w.ProfileSource, _, _ = c.st.Setting(SetWarpProfileSource)
	warpMemo.Lock()
	mr := warpMemo.m[c.warpMemoKey()]
	warpMemo.Unlock()
	w.MemoOKAgoMin, w.MemoDownAgoMin = minutesAgo(mr.okAt), minutesAgo(mr.downAt)
	w.TriedAgoMin = minutesAgo(c.warpTriedAt(c.cfg.NetID()))
	if all, err := c.st.Settings(); err == nil {
		for k, v := range all {
			switch {
			case strings.HasPrefix(k, "warp.net.") && v != "":
				w.NetsRemembered++
			case strings.HasPrefix(k, "warp.tried."):
				w.NetsTried++
			case k == warpNetRestartKey && v != "":
				var sec int64
				if _, err := fmt.Sscan(v, &sec); err == nil && sec > 0 {
					w.NetRestartAgo = minutesAgo(time.Unix(sec, 0))
				}
			}
		}
	}
	x.WarpExt = w

	// правила маршрутизации: только счётчики
	if rules, err := c.RouteRules(); err == nil {
		rt := ReportRouting{Rules: len(rules), ByAction: map[string]int{}, Desync: map[string]int{}}
		for _, ru := range rules {
			if ru.Enabled {
				rt.Enabled++
			}
			rt.ByAction[ru.Action]++
			if ru.Desync != nil {
				rt.Desync[ru.Desync.Profile]++
			}
			if ru.TLSFragment || ru.TLSRecordFragment {
				rt.TLSFrag++
			}
			if ru.TLSSpoof != "" {
				rt.TLSSpoof++
			}
			if ru.Via != nil {
				rt.WithVia++
			}
		}
		x.Routing = rt
	}
	if v, _, _ := c.st.Setting("routing.mode"); v != "" {
		x.Routing.Mode = v
	}

	// цели: название, политика и состояние без узлов и адресов
	if ts, err := c.Targets(); err == nil {
		for _, t := range ts {
			x.Targets = append(x.Targets, fmt.Sprintf("%s: узел=%s деградация=%v провалов=%d последняя проверка ok=%v", t.ID, reportNodeKind(t.Node), t.Degraded, t.Fails, t.Last.OK))
		}
	}

	// страны выхода: топ по числу узлов и сколько из них живо сейчас
	c.reportCountriesTop(x)

	// последние события и хвост журнала
	if evs, err := c.st.LastEvents(80); err == nil {
		for _, e := range evs {
			x.Events = append(x.Events, reportFreeText(fmt.Sprintf("%s %s %s %s", e.At.UTC().Format("01-02 15:04:05"), e.Kind, e.Initiator, e.Detail)))
		}
	}
	if tail, err := SanitizedLogTail(filepath.Join(c.cfg.StateDir, "brodd.log"), 24<<10); err == nil {
		lines := strings.Split(strings.TrimRight(tail, "\n"), "\n")
		if len(lines) > 150 {
			lines = lines[len(lines)-150:]
		}
		for _, l := range lines {
			x.Log = append(x.Log, reportFreeText(l))
		}
	}
	_ = ctx
}

var reDomain = regexp.MustCompile(`(?i)\b(?:[a-z0-9_-]+\.)+[a-z]{2,}\b`)

// reportFreeText чистит свободный текст (события, журнал): после обычной чистки адресов любые имена хостов заменяются на <dom>.
func reportFreeText(s string) string {
	return reDomain.ReplaceAllString(reportMask(s, nil), "<dom>")
}

// reportNodeKind: выбор цели без идентификатора узла.
func reportNodeKind(sel string) string {
	switch sel {
	case "":
		return "не выбран"
	case store.SelDirect:
		return "direct"
	case store.SelWarp:
		return "warp"
	}
	return "узел"
}

func (c *Core) reportCountriesTop(x *ReportExt) {
	exits, err := c.st.ExitInfos()
	if err != nil {
		return
	}
	hist, err := c.st.Histories(c.netKey(), c.cfg.Now())
	if err != nil {
		hist = nil
	}
	now := c.cfg.Now()
	count := map[string]*ReportCountry{}
	for id, e := range exits {
		cc := strings.ToUpper(e.Country)
		if cc == "" {
			continue
		}
		rc := count[cc]
		if rc == nil {
			rc = &ReportCountry{Country: cc}
			count[cc] = rc
		}
		rc.Nodes++
		if h, ok := hist[id]; ok && !h.L2OK.IsZero() && now.Sub(h.L2OK) <= c.cfg.AltFresh && !h.L2OK.Before(h.LastFail) {
			rc.Alive++
		}
	}
	for _, rc := range count {
		x.Countries = append(x.Countries, *rc)
	}
	sort.Slice(x.Countries, func(i, j int) bool { return x.Countries[i].Nodes > x.Countries[j].Nodes })
	if len(x.Countries) > 15 {
		x.Countries = x.Countries[:15]
	}
}

// text дописывает расширенные разделы к текстовому отчёту.
func (x *ReportExt) text(b *strings.Builder) {
	if x == nil {
		return
	}
	rt := x.Runtime
	fmt.Fprintf(b, "\n== Процесс и хост ==\nGo %s, процессоров %d, горутин %d, память: куча %d МБ, всего у ОС %d МБ, работает %d мин, часовой пояс %s, база %d МБ, режим сети: %s\n",
		rt.Go, rt.CPUs, rt.Goroutines, rt.HeapMB, rt.SysMB, rt.UptimeMin, rt.TZ, rt.DBMB, orDash(rt.NetMode))
	a := x.Active
	switch {
	case a.Warp:
		fmt.Fprintf(b, "\n== Активный выход ==\nWARP (с %d мин назад, выбрал: %s); узлов %d, в источниках %d\n", a.SinceMin, orDash(a.By), a.Total, a.Present)
	case a.Direct:
		fmt.Fprintf(b, "\n== Активный выход ==\nнапрямую (с %d мин назад, выбрал: %s); узлов %d, в источниках %d\n", a.SinceMin, orDash(a.By), a.Total, a.Present)
	case a.Proto != "":
		fmt.Fprintf(b, "\n== Активный выход ==\nпротокол %s, класс %s, страна выхода %s, с %d мин назад, выбрал: %s; узлов %d, в источниках %d\n", a.Proto, a.Class, orDash(a.Country), a.SinceMin, orDash(a.By), a.Total, a.Present)
	default:
		fmt.Fprintf(b, "\n== Активный выход ==\nнет (VPN выключен или узел не выбран); узлов %d, в источниках %d\n", a.Total, a.Present)
	}
	w := x.WarpExt
	fmt.Fprintf(b, "\n== WARP подробно ==\nтранспорт: %s, автоподбор: %v (выключен приложением при выборе WireGuard: %v), подбор идёт: %v, источник профиля: %s, автопрофиль: %v, свой AWG: %v\n"+
		"не отвечает: %d мин; последний успех %d мин назад, последнее падение %d мин назад (−1 — не было); ядру %d с\n"+
		"сетей с запомненным профилем: %d, сетей с подбором: %d, подбор в этой сети %d мин назад, пересоздание из-за смены сети %d мин назад\n",
		orDash(w.Transport), w.Auto, w.AutoOffByMode, w.Scanning, orDash(w.ProfileSource), w.AutoProfile, w.OwnAWG, w.DownMin, w.MemoOKAgoMin, w.MemoDownAgoMin, w.CoreAgeSec,
		w.NetsRemembered, w.NetsTried, w.TriedAgoMin, w.NetRestartAgo)
	g := x.Routing
	fmt.Fprintf(b, "\n== Маршрутизация ==\nрежим: %s, правил %d (включено %d), по действиям: %v, desync: %v, дробление TLS: %d, подмена SNI: %d, с выбранным выходом: %d\n",
		orDash(g.Mode), g.Rules, g.Enabled, g.ByAction, g.Desync, g.TLSFrag, g.TLSSpoof, g.WithVia)
	if len(x.Targets) > 0 {
		b.WriteString("\n== Цели ==\n" + strings.Join(x.Targets, "\n") + "\n")
	}
	if len(x.Countries) > 0 {
		b.WriteString("\n== Страны выхода (узлов / живых сейчас) ==\n")
		for _, cc := range x.Countries {
			fmt.Fprintf(b, "%s: %d / %d\n", cc.Country, cc.Nodes, cc.Alive)
		}
	}
	if len(x.Events) > 0 {
		b.WriteString("\n== Последние события (UTC) ==\n" + strings.Join(x.Events, "\n") + "\n")
	}
	if len(x.Log) > 0 {
		b.WriteString("\n== Хвост журнала ядра ==\n" + strings.Join(x.Log, "\n") + "\n")
	}
}

var _ = prober.Sanitize
