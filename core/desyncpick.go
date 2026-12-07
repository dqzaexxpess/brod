package core

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"brod/engine"
	"brod/killswitch"
)

// Автоподбор профиля desync под провайдера (ишью #2). Перебирает пресеты DesyncCandidates и несколько вариантов (точка разреза, TTL), каждый
// против тестовых доменов, меряет успех и время и ранжирует. Желанный результат — профиль, который открывает то, что без обхода не открывается.
//
// Проба идёт не через outbound напрямую (он обходит маршрутизатор, а desync — действие правила), а через временный движок: вход mixed на
// loopback, одно правило route-options с desync, выход direct. Так нарезает именно тот код, что нарезает боевой трафик. Временный движок
// поднимается так же, как «проверка правила» (ruletest.go): в нём нет TUN; если VPN включён, сокеты привязаны к физическому интерфейсу
// (auto_detect_interface) и помечены меткой киллсвитча, то есть идут мимо туннеля тем же путём, что прямые соединения боевого движка.

// DefaultDesyncProbeDomains — тестовые домены по умолчанию: YouTube (ради него шаблон) и два других, которые режут по SNI.
var DefaultDesyncProbeDomains = []string{"www.youtube.com", "i.ytimg.com", "discord.com"}

// SetDesyncProbeDomains — настройка «тестовые домены автоподбора desync»: список через запятую (до 6 имён сайтов); пусто — DefaultDesyncProbeDomains.
// Запрос с непустым списком доменов (brodctl desync pick -domain) её перекрывает.
const SetDesyncProbeDomains = "desync.probe_domains"

func desyncProbeDomainsSetting(v string) error {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	_, err := normDesyncDomains([]string{v})
	return err
}

// DPIBypassDomains — домены шаблона «Обход DPI без VPN» (зеркало dpiBypassDomains в app/lib/src/extras.dart).
var DPIBypassDomains = []string{"youtube.com", "youtu.be", "youtube-nocookie.com", "ytimg.com", "googlevideo.com", "ggpht.com", "youtubei.googleapis.com"}

// Названия правил шаблона «Обход DPI без VPN»: по ним автоподбор находит правило, в которое пишет результат.
const (
	dpiRuleDirectTitle = "Обход DPI без VPN: напрямую"
	dpiRuleQUICTitle   = "Обход DPI без VPN: QUIC → TCP"
	dpiRulePrefix      = "Обход DPI без VPN"
)

const (
	desyncProbeTimeout = 7 * time.Second // на один домен: рукопожатие и первый ответ
	maxDesyncPickTop   = 50
	defaultDesyncTop   = 5
	maxDesyncDomains   = 6
)

// ErrDesyncPickBusy — подбор уже идёт (одна за раз: он поднимает десяток временных движков и ходит по сети).
var ErrDesyncPickBusy = errors.New("подбор desync уже идёт")

// DesyncPickReq — запрос подбора.
type DesyncPickReq struct {
	Domains []string `json:"domains,omitempty"` // тестовые домены; пусто — DefaultDesyncProbeDomains
	Top     int      `json:"top,omitempty"`     // сколько лучших вернуть (0 — 5)
	Apply   bool     `json:"apply,omitempty"`   // записать победителя в правило шаблона «Обход DPI без VPN» (или создать правила)
}

// DesyncPickDomain — итог пробы одного домена.
type DesyncPickDomain struct {
	Domain string `json:"domain"`
	OK     bool   `json:"ok"`
	MS     int    `json:"ms,omitempty"`    // рукопожатие и первый ответ
	Error  string `json:"error,omitempty"` // коротко: что оборвалось
}

// DesyncPickItem — итог одного набора.
type DesyncPickItem struct {
	Name    string             `json:"name"`
	Title   string             `json:"title"`
	Rule    *DesyncRule        `json:"rule,omitempty"` // что запишется в правило (auto+пресет или custom); у «без обхода» нет
	OK      int                `json:"ok"`
	Total   int                `json:"total"`
	AvgMS   int                `json:"avg_ms"` // среднее по успешным пробам
	Domains []DesyncPickDomain `json:"domains"`
}

// DesyncPickResp — ответ подбора.
type DesyncPickResp struct {
	GOOS     string           `json:"goos"`
	Domains  []string         `json:"domains"`
	Baseline DesyncPickItem   `json:"baseline"` // без обхода
	Results  []DesyncPickItem `json:"results"`  // лучшие первыми, не больше Top
	Best     *DesyncPickItem  `json:"best,omitempty"`
	Applied  bool             `json:"applied"`
	RuleID   string           `json:"rule_id,omitempty"` // правило, в которое записан профиль
	Note     string           `json:"note,omitempty"`
}

// desyncTry — один набор к пробе. Rule == nil — «без обхода» (контроль).
type desyncTry struct {
	Name, Title string
	Rule        *DesyncRule // поля для движка (custom)
	Apply       DesyncRule  // что записывать в правило
}

// desyncVariants — производные пресетов: другая точка разреза и другой TTL. Берутся, только если базовый пресет есть у платформы.
var desyncVariants = []struct {
	base, name, title string
	mutate            func(*DesyncRule)
}{
	{"split-sni", "split-midsld", "Разрез в середине домена второго уровня", func(r *DesyncRule) { r.Split = []string{"midsld"} }},
	{"split-sni", "split-sniext", "Разрез перед расширением server_name и в имени", func(r *DesyncRule) { r.Split = []string{"sni_ext", "sni_mid"} }},
	{"split-sni", "split-1", "Разрез после первого байта записи", func(r *DesyncRule) { r.Split = []string{"1", "sni_mid"} }},
	{"disorder-midsld", "disorder-midsld-ttl3", "Первый кусок позже второго, TTL куска 3", func(r *DesyncRule) { r.FakeTTL = 3 }},
	{"disorder-midsld", "disorder-midsld-ttl8", "Первый кусок позже второго, TTL куска 8", func(r *DesyncRule) { r.FakeTTL = 8 }},
	{"fake-ttl", "fake-ttl-2", "Ложный ClientHello с TTL 2, затем разрез", func(r *DesyncRule) { r.FakeTTL = 2 }},
	{"fake-ttl", "fake-ttl-5", "Ложный ClientHello с TTL 5, затем разрез", func(r *DesyncRule) { r.FakeTTL = 5 }},
	{"fake-ttl", "fake-ttl-6", "Ложный ClientHello с TTL 6, затем разрез", func(r *DesyncRule) { r.FakeTTL = 6 }},
	{"fake-ttl", "fake-ttl-10", "Ложный ClientHello с TTL 10, затем разрез", func(r *DesyncRule) { r.FakeTTL = 10 }},
	{"fake-ttl", "fake-ttl-12", "Ложный ClientHello с TTL 12, затем разрез", func(r *DesyncRule) { r.FakeTTL = 12 }},
	{"fake-ttl", "fake-ttl-3", "Ложный ClientHello с TTL 3, затем разрез", func(r *DesyncRule) { r.FakeTTL = 3 }},
	{"fake-ttl", "fake-ttl-8", "Ложный ClientHello с TTL 8, затем разрез", func(r *DesyncRule) { r.FakeTTL = 8 }},
}

// desyncPickTries — наборы для перебора на платформе goos: пресеты, затем варианты. Первым не включается «без обхода» (его ставит вызывающий).
func desyncPickTries(goos string) []desyncTry {
	var out []desyncTry
	have := map[string]bool{}
	for _, p := range DesyncCandidates(goos) {
		r := p.Rule
		r.Split = append([]string(nil), p.Rule.Split...)
		have[p.Name] = true
		out = append(out, desyncTry{Name: p.Name, Title: p.Title, Rule: &r, Apply: DesyncRule{Profile: DesyncAuto, Preset: p.Name}})
	}
	for _, v := range desyncVariants {
		if !have[v.base] {
			continue
		}
		base, _ := desyncPresetByName(v.base)
		r := base.Rule
		r.Split = append([]string(nil), base.Rule.Split...)
		v.mutate(&r)
		ap := r
		ap.Split = append([]string(nil), r.Split...)
		out = append(out, desyncTry{Name: v.name, Title: v.title, Rule: &r, Apply: ap})
	}
	return out
}

// desyncProbeEnv — внешние зависимости пробы (в тестах подменяются; пустые поля — боевые).
type desyncProbeEnv struct {
	target       func(host string) string      // куда на самом деле стучаться для домена (по умолчанию host:443)
	tlsConf      func(host string) *tls.Config // настройки TLS клиента (по умолчанию проверка по системным корням)
	timeout      time.Duration                 // на домен
	bypassTUN    bool                          // VPN включён: сокеты временного движка мимо туннеля
	localDNS     string                        // резолвер для имён (пусто — не задавать, в тестах цели — адреса)
	localDNSPort int                           // порт резолвера; 0 — стандартный
}

// androidDNSProxy — локальный DNS-прокси ядра на Android (там нет resolv.conf); на других платформах и без прокси ok=false.
func androidDNSProxy(goos string) (host string, port int, ok bool) {
	if goos != "android" {
		return "", 0, false
	}
	return localDNSProxy()
}

func (e desyncProbeEnv) targetOf(host string) string {
	if e.target != nil {
		return e.target(host)
	}
	return net.JoinHostPort(host, "443")
}

func (e desyncProbeEnv) timeoutOr() time.Duration {
	if e.timeout > 0 {
		return e.timeout
	}
	return desyncProbeTimeout
}

// desyncProbeConfig — конфиг временного движка: вход mixed на loopback, правило desync, выход direct.
func desyncProbeConfig(port int, d *DesyncRule, env desyncProbeEnv) ([]byte, error) {
	rules := []any{map[string]any{"action": "sniff"}}
	rule := map[string]any{"inbound": []string{"in"}, "outbound": OutDirect}
	if d != nil {
		o := d.engineObject(runtime.GOOS)
		if o == nil {
			return nil, fmt.Errorf("набор desync пуст")
		}
		rule["desync"] = o
	}
	rules = append(rules, rule)
	route := map[string]any{"rules": rules, "final": OutDirect}
	cfg := map[string]any{
		"log":       map[string]any{"level": "error"},
		"inbounds":  []any{map[string]any{"type": "mixed", "tag": "in", "listen": "127.0.0.1", "listen_port": port}},
		"outbounds": []any{map[string]any{"type": "direct", "tag": OutDirect}},
		"route":     route,
	}
	if env.bypassTUN {
		route["auto_detect_interface"] = true
		if engineMarksSockets(runtime.GOOS) {
			route["default_mark"] = killswitch.DefaultMark
		}
	}
	if env.localDNS != "" {
		srv := map[string]any{"type": "udp", "tag": "local", "server": env.localDNS}
		if env.localDNSPort != 0 {
			srv["server_port"] = env.localDNSPort
		}
		cfg["dns"] = map[string]any{"servers": []any{srv}}
		route["default_domain_resolver"] = "local"
	}
	return json.Marshal(cfg)
}

func freeLoopbackPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// probeDomains прогоняет домены через временный движок с набором d (nil — без обхода): по одному соединению на домен, параллельно.
func probeDomains(ctx context.Context, d *DesyncRule, domains []string, env desyncProbeEnv) ([]DesyncPickDomain, error) {
	port, err := freeLoopbackPort()
	if err != nil {
		return nil, err
	}
	cfg, err := desyncProbeConfig(port, d, env)
	if err != nil {
		return nil, err
	}
	eng, err := engine.NewFromJSON("error", cfg)
	if err != nil {
		return nil, fmt.Errorf("временный движок: %w", err)
	}
	defer eng.Close()
	res := make([]DesyncPickDomain, len(domains))
	var wg sync.WaitGroup
	for i, dom := range domains {
		wg.Add(1)
		go func(i int, dom string) {
			defer wg.Done()
			res[i] = probeOneDomain(ctx, port, dom, env)
		}(i, dom)
	}
	wg.Wait()
	return res, nil
}

// probeOneDomain: CONNECT через вход временного движка, рукопожатие TLS с именем домена и один запрос HTTP; успех — любой ответ HTTP.
func probeOneDomain(ctx context.Context, port int, host string, env desyncProbeEnv) DesyncPickDomain {
	out := DesyncPickDomain{Domain: host}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, env.timeoutOr())
	defer cancel()
	fail := func(err error) DesyncPickDomain {
		out.Error = shortErr(err)
		if ctx.Err() != nil && !strings.Contains(out.Error, "время") {
			out.Error = "время ожидания вышло"
		}
		return out
	}
	var conn net.Conn
	var err error
	var dl net.Dialer
	for i := 0; i < 20; i++ { // вход поднимается асинхронно
		conn, err = dl.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err == nil || ctx.Err() != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		return fail(err)
	}
	defer conn.Close()
	if dd, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dd)
	}
	go func() { // обрыв по контексту рвёт и блокирующее чтение
		<-ctx.Done()
		_ = conn.Close()
	}()
	target := env.targetOf(host)
	if _, err = fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		return fail(err)
	}
	br := bufio.NewReader(conn)
	cr, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return fail(err)
	}
	if cr.StatusCode != 200 {
		return fail(fmt.Errorf("вход ответил %d", cr.StatusCode))
	}
	var tc *tls.Config
	if env.tlsConf != nil {
		tc = env.tlsConf(host)
	} else {
		tc = &tls.Config{ServerName: host}
	}
	tc = tc.Clone()
	tc.NextProtos = []string{"http/1.1"}
	tconn := tls.Client(&bufConn{Conn: conn, r: br}, tc)
	if err = tconn.HandshakeContext(ctx); err != nil {
		return fail(fmt.Errorf("рукопожатие TLS: %w", err))
	}
	if _, err = fmt.Fprintf(tconn, "GET / HTTP/1.1\r\nHost: %s\r\nUser-Agent: Mozilla/5.0\r\nAccept: */*\r\nConnection: close\r\n\r\n", host); err != nil {
		return fail(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(tconn), &http.Request{Method: http.MethodGet})
	if err != nil {
		return fail(fmt.Errorf("ответ HTTP: %w", err))
	}
	resp.Body.Close()
	out.OK = true
	out.MS = int(time.Since(start) / time.Millisecond)
	return out
}

// bufConn читает через bufio.Reader, который уже мог забрать байты после ответа на CONNECT.
type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }

// pickDesync перебирает наборы (первым идёт контроль «без обхода»), возвращает все итоги в порядке перебора. progress (может быть nil)
// зовётся после каждого набора.
func pickDesync(ctx context.Context, tries []desyncTry, domains []string, env desyncProbeEnv, progress func(done, total int)) (baseline DesyncPickItem, all []DesyncPickItem, err error) {
	run := func(t desyncTry) (DesyncPickItem, error) {
		ds, err := probeDomains(ctx, t.Rule, domains, env)
		if err != nil {
			return DesyncPickItem{}, err
		}
		it := DesyncPickItem{Name: t.Name, Title: t.Title, Total: len(ds), Domains: ds}
		sum := 0
		for _, d := range ds {
			if d.OK {
				it.OK++
				sum += d.MS
			}
		}
		if it.OK > 0 {
			it.AvgMS = sum / it.OK
		}
		if t.Rule != nil {
			ap := t.Apply
			it.Rule = &ap
		}
		return it, nil
	}
	total := len(tries) + 1
	if baseline, err = run(desyncTry{Name: "none", Title: "Без обхода (контроль)"}); err != nil {
		return
	}
	if progress != nil {
		progress(1, total)
	}
	for i, t := range tries {
		if ctx.Err() != nil {
			return baseline, all, ctx.Err()
		}
		it, e := run(t)
		if e != nil {
			return baseline, all, e
		}
		all = append(all, it)
		if progress != nil {
			progress(i+2, total)
		}
	}
	sortDesyncItems(all)
	return baseline, all, nil
}

// sortDesyncItems — больше открывшихся доменов лучше, при равенстве быстрее; при полном равенстве порядок перебора (пресеты проще вариантов).
func sortDesyncItems(items []DesyncPickItem) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.OK != b.OK {
			return a.OK > b.OK
		}
		if a.OK == 0 {
			return false
		}
		return a.AvgMS < b.AvgMS
	})
}

// normDesyncDomains приводит список доменов к виду имён сайтов; пусто — по умолчанию.
func normDesyncDomains(in []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, raw := range in {
		for _, d := range strings.Split(raw, ",") {
			d = strings.ToLower(strings.TrimSpace(d))
			if d == "" || seen[d] {
				continue
			}
			if !spoofHostRe.MatchString(d) || len(d) > 253 {
				return nil, fmt.Errorf("%w: домен %q: нужно имя сайта вроде www.example.com", ErrInvalid, d)
			}
			seen[d] = true
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return append([]string(nil), DefaultDesyncProbeDomains...), nil
	}
	if len(out) > maxDesyncDomains {
		return nil, fmt.Errorf("%w: доменов не больше %d", ErrInvalid, maxDesyncDomains)
	}
	return out, nil
}

// desyncDomains — тестовые домены: из запроса, иначе из настройки desync.probe_domains, иначе по умолчанию.
func (c *Core) desyncDomains(req []string) ([]string, error) {
	if len(req) == 0 {
		if v, ok, err := c.st.Setting(SetDesyncProbeDomains); err == nil && ok {
			req = []string{v}
		}
	}
	return normDesyncDomains(req)
}

// DesyncPick подбирает профиль desync под сеть. Apply: победитель, который открывает больше доменов, чем контроль «без обхода»,
// записывается в правило шаблона «Обход DPI без VPN»; применение (перезапуск VPN) делает вызывающий (API).
func (c *Core) DesyncPick(ctx context.Context, req DesyncPickReq, initiator string) (DesyncPickResp, error) {
	var resp DesyncPickResp
	domains, err := c.desyncDomains(req.Domains)
	if err != nil {
		return resp, err
	}
	if req.Top < 0 || req.Top > maxDesyncPickTop {
		return resp, fmt.Errorf("%w: top от 1 до %d", ErrInvalid, maxDesyncPickTop)
	}
	if !c.desyncBusy.CompareAndSwap(false, true) {
		return resp, ErrDesyncPickBusy
	}
	defer c.desyncBusy.Store(false)
	env := desyncProbeEnv{bypassTUN: c.cfg.TUN.Enabled}
	if env.bypassTUN {
		env.localDNS = c.cfg.TUN.LocalDNS
		if env.localDNS == "" {
			env.localDNS = SystemDNS()
		}
	} else if host, port, ok := androidDNSProxy(runtime.GOOS); ok {
		env.localDNS, env.localDNSPort = host, port // на Android резолвер системы из процесса не прочитать: как у проверки QUIC, через локальный прокси
	} else {
		env.localDNS = SystemDNS()
	}
	base, all, err := pickDesync(ctx, desyncPickTries(runtime.GOOS), domains, env, nil)
	if err != nil {
		return resp, err
	}
	resp = buildDesyncResp(runtime.GOOS, domains, base, all, req.Top)
	if req.Apply {
		if resp.Best == nil {
			return resp, nil
		}
		id, note, err := c.applyDesyncRule(*resp.Best.Rule, initiator)
		if err != nil {
			return resp, err
		}
		c.rememberDesync(*resp.Best.Rule)
		resp.Applied, resp.RuleID = true, id
		if note != "" {
			resp.Note = strings.TrimSpace(resp.Note + " " + note)
		}
	}
	return resp, nil
}

// buildDesyncResp собирает ответ: Best — первый набор, открывший больше доменов, чем контроль.
func buildDesyncResp(goos string, domains []string, base DesyncPickItem, all []DesyncPickItem, top int) DesyncPickResp {
	if top == 0 {
		top = defaultDesyncTop
	}
	r := DesyncPickResp{GOOS: goos, Domains: domains, Baseline: base}
	if len(all) > 0 && all[0].OK > base.OK {
		b := all[0]
		r.Best = &b
	}
	if top > len(all) {
		top = len(all)
	}
	r.Results = all[:top]
	switch {
	case base.OK == base.Total && base.Total > 0:
		r.Note = "Без обхода все тестовые домены открываются: у этой сети обход не нужен (или она не режет по SNI)."
		r.Best = nil
	case r.Best == nil:
		r.Note = "Ни один набор не открыл больше доменов, чем без обхода: у этого провайдера desync не помог (или сеть недоступна)."
	}
	return r
}

// applyDesyncRule записывает профиль в правило шаблона «Обход DPI без VPN» (прямое, по доменам YouTube); если шаблона в списке нет,
// добавляет оба его правила в начало. Старые приёмы (tls_fragment, tls_record_fragment, tls_spoof) в правиле снимаются: с desync они несовместимы.
func (c *Core) applyDesyncRule(d DesyncRule, initiator string) (id, note string, err error) {
	rs, err := c.RouteRules()
	if err != nil {
		return "", "", err
	}
	for i := range rs {
		if rs[i].Action == ActionDirect && strings.HasPrefix(rs[i].Title, dpiRulePrefix) && !strings.Contains(rs[i].Title, "QUIC") {
			ds := d
			ds.Split = append([]string(nil), d.Split...)
			rs[i].Desync = &ds
			rs[i].TLSFragment, rs[i].TLSRecordFragment, rs[i].TLSSpoof, rs[i].TLSSpoofMethod = false, false, "", ""
			if !rs[i].Enabled {
				note = "Правило шаблона выключено: включите его, чтобы профиль заработал."
			}
			return rs[i].ID, note, c.PutRouteRules(rs, initiator)
		}
	}
	ds := d
	ds.Split = append([]string(nil), d.Split...)
	direct := RouteRule{ID: newRuleID(), Title: dpiRuleDirectTitle, Enabled: true, Action: ActionDirect, Match: RouteMatch{DomainSuffix: append([]string(nil), DPIBypassDomains...)}, Desync: &ds}
	quic := RouteRule{ID: newRuleID(), Title: dpiRuleQUICTitle, Enabled: true, Action: ActionBlock, Match: RouteMatch{Network: "udp", Port: []int{443}, DomainSuffix: append([]string(nil), DPIBypassDomains...)}}
	rs = append([]RouteRule{quic, direct}, rs...)
	return direct.ID, "Правил шаблона «Обход DPI без VPN» не было: добавлены оба.", c.PutRouteRules(rs, initiator)
}
