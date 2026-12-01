package core

// Замер QUIC Opener на сети владельца: «brodctl quic test», POST /v1/quic/test. Какие приманки пропускает фильтр конкретного провайдера,
// заранее неизвестно, поэтому узел hysteria2/tuic пробуется поочерёдно с каждым вариантом приманки, а лучший можно применить одной командой.
//
// Режим Opener — часть конфига движка (блок lx.sniff_guard читается при запуске), в работающем движке его не сменить. Поэтому каждая попытка идёт
// во ВРЕМЕННОМ движке с одним лишь блоком lx варианта: работающий VPN и его охранник не затрагиваются. Маршрут и DNS временного движка берутся
// у боевого (при включённом TUN: auto_detect_interface, метка сокетов киллсвитча, локальный DNS), иначе его сокеты ушли бы в туннель или под
// киллсвитч, и проверялась бы не сеть провайдера. Проба — тот же L2, что у обычных проверок узла (рукопожатие и HTTPS GET через узел), по
// прямому пути без WARP: цепочки и via_warp здесь не участвуют (Opener охраняет прямой путь).

import (
	"context"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"brod/engine"
	"brod/killswitch"
	"brod/prober"
	"brod/store"
	"github.com/sagernet/sing/common/json"
)

// Значения по умолчанию замера.
const (
	QUICTestRepeats  = 2               // попыток на вариант и узел
	QUICTestMaxRep   = 5               // предел повторов
	QUICTestNodes    = 2               // узлов, когда узел не назван
	QUICTestMaxNodes = 8               // предел узлов при -all
	QUICTestTotal    = 5 * time.Minute // общий предел времени замера
	quicTestParallel = 3               // узлов одновременно (варианты одного узла идут по очереди)
	quicTestMinTO    = 2 * time.Second // границы таймаута одной попытки
	quicTestMaxTO    = 30 * time.Second
)

// QUICTestOptions — параметры замера; нули — значения по умолчанию.
type QUICTestOptions struct {
	Node     string                 // ID или префикс узла; пусто — автовыбор
	All      bool                   // все узлы hysteria2/tuic (не больше QUICTestMaxNodes)
	Variants []engine.OpenerOptions // пусто — engine.DefaultOpenerVariants()
	Repeats  int                    // попыток на вариант и узел (по умолчанию 2)
	Timeout  time.Duration          // предел одной попытки (по умолчанию prober.L2Timeout)
	MaxNodes int                    // сколько узлов брать при автовыборе (по умолчанию 2)
}

// QUICAttempt — итог одной попытки.
type QUICAttempt struct {
	OK     bool   `json:"ok"`
	Ms     int64  `json:"ms"`
	Class  string `json:"class,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// QUICTestCell — итог варианта на одном узле.
type QUICTestCell struct {
	Node     string `json:"node"`
	Variant  string `json:"variant"`
	Tries    int    `json:"tries"`
	OK       int    `json:"ok"`
	MedianMs int64  `json:"median_ms,omitempty"` // медиана времени успешных попыток
	Class    string `json:"class,omitempty"`     // класс последнего отказа
	Detail   string `json:"detail,omitempty"`
}

// QUICTestNode — узел, на котором шёл замер.
type QUICTestNode struct {
	ID     string `json:"id"`
	Proto  string `json:"proto"`
	Server string `json:"server"`
	Port   int    `json:"port"`
}

// QUICTestRow — сводка варианта по всем узлам: то, что показывается в таблице.
type QUICTestRow struct {
	Variant  string `json:"variant"`
	Mode     string `json:"mode"`
	Count    int    `json:"count,omitempty"`
	Length   int    `json:"length,omitempty"`
	TTL      int    `json:"ttl,omitempty"`
	Tries    int    `json:"tries"`
	OK       int    `json:"ok"`
	Nodes    int    `json:"nodes"`
	NodesOK  int    `json:"nodes_ok"` // узлов, где вариант сработал хотя бы раз
	MedianMs int64  `json:"median_ms,omitempty"`
	Class    string `json:"class,omitempty"`
	Result   string `json:"result"` // works | partial | fails | skipped
}

// QUICTestReport — итог замера.
type QUICTestReport struct {
	Nodes    []QUICTestNode    `json:"nodes"`
	Cells    []QUICTestCell    `json:"cells"`
	Rows     []QUICTestRow     `json:"rows"`
	Best     string            `json:"best,omitempty"`     // вариант для применения; пусто — применять нечего
	Settings map[string]string `json:"settings,omitempty"` // значения настроек для Best
	Verdict  string            `json:"verdict"`
	Notes    []string          `json:"notes,omitempty"`
	TookMs   int64             `json:"took_ms"`
}

// QUICSettingsOf — значения настроек quic.* для варианта (нули — «по умолчанию»).
func QUICSettingsOf(o engine.OpenerOptions) map[string]string {
	length := o.Length
	if o.Mode != engine.OpenerAutoV2 && o.Mode != engine.OpenerOnV2 {
		length = 0
	}
	if o.Mode == engine.OpenerOff {
		o = engine.OpenerOptions{Mode: o.Mode}
		length = 0
	}
	return map[string]string{
		SetQUICOpener:      o.Mode,
		SetQUICOpenerCount: fmt.Sprint(o.Count),
		SetQUICOpenerLen:   fmt.Sprint(length),
		SetQUICOpenerTTL:   fmt.Sprint(o.TTL),
	}
}

// ApplyQUICVariant записывает настройки варианта (запись вида on_v2:c3:l600). Ядро читает их при создании, поэтому владелец ядра
// (API) после вызова перезапускает его один раз.
func (c *Core) ApplyQUICVariant(spec, initiator string) (map[string]string, error) {
	o, err := engine.ParseOpenerVariant(spec)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	vals := QUICSettingsOf(o)
	keys := []string{SetQUICOpenerCount, SetQUICOpenerLen, SetQUICOpenerTTL, SetQUICOpener} // режим последним: при сбое посередине остаётся прежний режим
	for _, k := range keys {
		if err := c.SetSetting(k, vals[k], initiator); err != nil {
			return nil, err
		}
	}
	return vals, nil
}

// quicTestBase — маршрут и DNS временного движка: как у боевого, но без входов и узлов.
func (c *Core) quicTestBase() map[string]any {
	base := map[string]any{"log": map[string]any{"level": "error"}}
	switch {
	case c.cfg.TUN.Enabled:
		// сокеты привязаны к физическому интерфейсу и несут метку движка (иначе они ушли бы в туннель или под киллсвитч)
		t := c.cfg.TUN.withDefaults()
		base["dns"] = map[string]any{"servers": []any{map[string]any{"type": "udp", "tag": "local", "server": t.LocalDNS}}, "final": "local"}
		route := map[string]any{"auto_detect_interface": true, "default_domain_resolver": "local"}
		if engineMarksSockets(runtime.GOOS) {
			route["default_mark"] = killswitch.DefaultMark
		}
		base["route"] = route
	case runtime.GOOS == "android":
		if host, port, ok := localDNSProxy(); ok {
			base["dns"] = map[string]any{"servers": []any{map[string]any{"type": "udp", "tag": "local", "server": host, "server_port": port}}, "final": "local"}
			base["route"] = map[string]any{"default_domain_resolver": "local"}
		} else if d := SystemDNS(); d != "" {
			base["dns"] = map[string]any{"servers": []any{map[string]any{"type": "udp", "tag": "local", "server": d}}, "final": "local"}
			base["route"] = map[string]any{"default_domain_resolver": "local"}
		}
	}
	return base
}

// quicAttempt — одна попытка во временном движке.
func (c *Core) quicAttempt(ctx context.Context, o engine.OpenerOptions, rec store.NodeRec, timeout time.Duration) QUICAttempt {
	if c.cfg.QUICAttempt != nil {
		return c.cfg.QUICAttempt(ctx, o, rec, timeout)
	}
	raw, err := json.Marshal(engine.OpenerTestConfig(c.quicTestBase(), o))
	if err != nil {
		return QUICAttempt{Class: "other", Detail: err.Error()}
	}
	eng, err := engine.NewFromJSON("error", raw)
	if err != nil {
		return QUICAttempt{Class: "engine", Detail: "временный движок: " + err.Error()}
	}
	defer eng.Close()
	if o.Mode != engine.OpenerOff && !eng.OpenerActive() {
		return QUICAttempt{Class: "unsupported", Detail: "движок собран без патча lx 0013: приманки недоступны"}
	}
	p, err := eng.NewProbe(rec.Opts)
	if err != nil {
		return QUICAttempt{Class: "other", Detail: "не создаётся: " + err.Error()}
	}
	defer p.Close()
	r := prober.L2Within(ctx, p, timeout)
	return QUICAttempt{OK: r.OK, Ms: r.LatencyMs, Class: string(r.Class), Detail: r.Detail}
}

// quicCandidates выбирает узлы замера: hysteria2/tuic (без Salamander и цепочек), избранные и живые в этой сети первыми, затем недавние;
// узлы с одним и тем же сервером не повторяются. В сети, где QUIC режут, такие узлы в этой сети не «живые» — поэтому живость лишь повышает порядок.
func (c *Core) quicCandidates(limit int) ([]store.NodeRec, error) {
	recs, err := c.st.Nodes(store.NodeFilter{OnlyPresent: true, WithOpts: true, HideInsecure: c.hideInsecure()})
	if err != nil {
		return nil, err
	}
	hist, _ := c.st.Histories(c.netKey(), c.cfg.Now())
	var cand []store.NodeRec
	for _, r := range recs {
		if !isChain(r) && engine.OpenerCoversNode(r.Opts) {
			cand = append(cand, r)
		}
	}
	rank := func(r store.NodeRec) int {
		n := 0
		if r.Favorite || r.Pinned {
			n += 2
		}
		if !hist[r.ID].L2OK.IsZero() {
			n++
		}
		return n
	}
	sort.SliceStable(cand, func(i, j int) bool {
		if ri, rj := rank(cand[i]), rank(cand[j]); ri != rj {
			return ri > rj
		}
		return cand[i].LastSeen.After(cand[j].LastSeen)
	})
	var out []store.NodeRec
	seen := map[string]bool{}
	for _, r := range cand {
		if seen[r.Server] {
			continue
		}
		seen[r.Server] = true
		out = append(out, r)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// QUICTest выполняет замер. Один замер за раз (иначе ErrBusy). Работающий VPN не затрагивается.
func (c *Core) QUICTest(ctx context.Context, opt QUICTestOptions) (QUICTestReport, error) {
	var rep QUICTestReport
	if opt.Repeats <= 0 {
		opt.Repeats = QUICTestRepeats
	}
	if opt.Repeats > QUICTestMaxRep {
		return rep, fmt.Errorf("%w: повторов не больше %d", ErrInvalid, QUICTestMaxRep)
	}
	if opt.Timeout == 0 {
		opt.Timeout = prober.L2Timeout
	}
	if opt.Timeout < quicTestMinTO || opt.Timeout > quicTestMaxTO {
		return rep, fmt.Errorf("%w: таймаут попытки от %s до %s", ErrInvalid, quicTestMinTO, quicTestMaxTO)
	}
	if len(opt.Variants) == 0 {
		opt.Variants = engine.DefaultOpenerVariants()
	}
	var nodes []store.NodeRec
	switch {
	case opt.Node != "":
		id, err := c.ResolveNode(opt.Node)
		if err != nil {
			return rep, err
		}
		rec, err := c.st.Node(id)
		if err != nil {
			return rep, err
		}
		if isChain(rec) || !engine.OpenerCoversNode(rec.Opts) {
			return rep, fmt.Errorf("%w: узел %s (%s) не охраняется Opener: нужен hysteria2 (без Salamander) или tuic", ErrInvalid, shortID(id), rec.Proto)
		}
		nodes = []store.NodeRec{rec}
	default:
		limit := opt.MaxNodes
		if limit <= 0 {
			limit = QUICTestNodes
		}
		if opt.All || limit > QUICTestMaxNodes {
			limit = QUICTestMaxNodes
		}
		var err error
		if nodes, err = c.quicCandidates(limit); err != nil {
			return rep, err
		}
		if len(nodes) == 0 {
			return rep, fmt.Errorf("%w: нет узлов hysteria2/tuic (без Salamander): Opener охраняет только их", ErrNoNode)
		}
	}
	c.quicTestMu.Lock()
	if c.quicTestRunning {
		c.quicTestMu.Unlock()
		return rep, ErrBusy
	}
	c.quicTestRunning = true
	c.quicTestMu.Unlock()
	defer func() { c.quicTestMu.Lock(); c.quicTestRunning = false; c.quicTestMu.Unlock() }()

	start := time.Now()
	tctx, cancel := context.WithTimeout(ctx, QUICTestTotal)
	defer cancel()
	cells := make([][]QUICTestCell, len(nodes))
	var wg sync.WaitGroup
	sem := make(chan struct{}, quicTestParallel)
	for i, n := range nodes {
		wg.Add(1)
		go func(i int, n store.NodeRec) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			for _, v := range opt.Variants { // варианты одного узла — по очереди: одновременные рукопожатия к одному серверу искажали бы друг друга
				cell := QUICTestCell{Node: n.ID, Variant: v.String()}
				var oks []int64
				for k := 0; k < opt.Repeats && tctx.Err() == nil; k++ {
					a := c.quicAttempt(tctx, v, n, opt.Timeout)
					if tctx.Err() != nil {
						break // прерванная попытка результатом не считается
					}
					cell.Tries++
					if a.OK {
						cell.OK++
						oks = append(oks, a.Ms)
					} else {
						cell.Class, cell.Detail = a.Class, prober.Sanitize(a.Detail)
					}
				}
				if cell.Tries == 0 {
					break
				}
				cell.MedianMs = medianMs(oks)
				cells[i] = append(cells[i], cell)
			}
		}(i, n)
	}
	wg.Wait()
	for i, n := range nodes {
		rep.Nodes = append(rep.Nodes, QUICTestNode{ID: n.ID, Proto: n.Proto, Server: n.Server, Port: n.Port})
		rep.Cells = append(rep.Cells, cells[i]...)
	}
	rep.TookMs = time.Since(start).Milliseconds()
	if err := ctx.Err(); err != nil {
		return rep, err
	}
	if tctx.Err() != nil {
		rep.Notes = append(rep.Notes, "замер прерван по общему времени: часть вариантов не проверена")
	}
	summarizeQUICTest(&rep, opt.Variants)
	return rep, nil
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func medianMs(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]int64(nil), v...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[len(s)/2]
}

// summarizeQUICTest сводит ячейки в таблицу вариантов и выбирает лучший.
//
// Правило выбора: у варианта доля успешных попыток по всем узлам; побеждает наибольшая доля, при равенстве — более ранний в списке (набор
// идёт от простого к сложному: off, затем одна приманка, затем их разновидности). Вариант без единого успеха не выбирается. Если off прошёл
// все попытки, Opener не нужен: QUIC на этой сети не режется (или режется не по первому пакету), и применять нечего.
func summarizeQUICTest(rep *QUICTestReport, variants []engine.OpenerOptions) {
	type acc struct {
		tries, ok, nodes, nodesOK int
		ms                        []int64
		class                     string
	}
	by := map[string]*acc{}
	for _, cell := range rep.Cells {
		a := by[cell.Variant]
		if a == nil {
			a = &acc{}
			by[cell.Variant] = a
		}
		a.tries += cell.Tries
		a.ok += cell.OK
		a.nodes++
		if cell.OK > 0 {
			a.nodesOK++
			a.ms = append(a.ms, cell.MedianMs)
		} else if cell.Class != "" {
			a.class = cell.Class
		}
	}
	bestIdx, bestRatio := -1, 0.0
	for i, v := range variants {
		name := v.String()
		row := QUICTestRow{Variant: name, Mode: v.Mode, Count: v.Count, Length: v.Length, TTL: v.TTL, Result: "skipped"}
		if a := by[name]; a != nil {
			row.Tries, row.OK, row.Nodes, row.NodesOK, row.MedianMs, row.Class = a.tries, a.ok, a.nodes, a.nodesOK, medianMs(a.ms), a.class
			switch {
			case a.ok == a.tries:
				row.Result = "works"
			case a.ok > 0:
				row.Result = "partial"
			default:
				row.Result = "fails"
			}
			if r := float64(a.ok) / float64(a.tries); r > bestRatio {
				bestIdx, bestRatio = i, r
			}
		}
		rep.Rows = append(rep.Rows, row)
	}
	for _, r := range rep.Rows {
		if r.Class == "unsupported" {
			rep.Notes = append(rep.Notes, "движок собран без патча lx 0013: приманки недоступны, замер бессмыслен")
			break
		}
	}
	offOK := false
	for _, r := range rep.Rows {
		if r.Mode == engine.OpenerOff && r.Result == "works" {
			offOK = true
		}
	}
	switch {
	case offOK:
		rep.Best, rep.Settings = engine.OpenerOff, QUICSettingsOf(engine.OpenerOptions{Mode: engine.OpenerOff})
		rep.Verdict = "QUIC без приманки проходит: на этой сети Opener не нужен (quic.opener = off)."
	case bestIdx >= 0:
		best := variants[bestIdx]
		rep.Best, rep.Settings = best.String(), QUICSettingsOf(best)
		row := rep.Rows[bestIdx]
		if bestRatio < 1 {
			rep.Verdict = fmt.Sprintf("Без приманки QUIC не проходит. Лучший вариант %s сработал не всегда (%d из %d попыток): он помогает, но нестабилен.", rep.Best, row.OK, row.Tries)
		} else {
			rep.Verdict = fmt.Sprintf("Без приманки QUIC не проходит; вариант %s проходит (%d из %d попыток).", rep.Best, row.OK, row.Tries)
		}
		if best.Mode == engine.OpenerOff {
			rep.Verdict = fmt.Sprintf("Лучший результат у off (%d из %d): приманки не помогли.", row.OK, row.Tries)
		}
	default:
		rep.Verdict = "Ни один вариант не прошёл. Это значит одно из двух: QUIC режется глубже, чем первым пакетом, или проверенные узлы недоступны сами по себе (не из-за QUIC)."
		rep.Notes = append(rep.Notes, "проверьте -node с узлом hysteria2/tuic, который заведомо работал в другой сети; если и он не проходит ни в одном варианте, приманки этой сети не помогут (остаются узлы поверх TCP)")
	}
	if len(rep.Nodes) > 0 && rep.Best != "" && rep.Best != engine.OpenerOff {
		for _, n := range rep.Nodes {
			if nodeWorks(rep.Cells, n.ID, rep.Best) {
				continue
			}
			rep.Notes = append(rep.Notes, fmt.Sprintf("на узле %s вариант %s не сработал: узлы ведут себя по-разному (фильтр по адресу или сам узел недоступен)", shortID(n.ID), rep.Best))
		}
	}
	rep.Notes = dedup(rep.Notes)
}

func nodeWorks(cells []QUICTestCell, node, variant string) bool {
	for _, c := range cells {
		if c.Node == node && c.Variant == variant {
			return c.OK > 0
		}
	}
	return false
}

func dedup(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range s {
		if !seen[x] && strings.TrimSpace(x) != "" {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
