package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"sort"
	"sync"
	"time"

	"brod/prober"
	"brod/warp"
)

// MASQUE как второй транспорт WARP: регистрация отдельного устройства, проба и выбор транспорта настройкой warp.transport. Под тегом «warp»
// в движке стоит либо wireguard-endpoint, либо outbound masque (config.go), поэтому цепочки (detour: warp), проверки и цели от транспорта не
// зависят. Подбор профилей (warpscan.go) и экспорт .conf — только для WireGuard.

var errWarpMasqueOnly = fmt.Errorf("%w: недоступно при транспорте MASQUE (подбор профилей и экспорт .conf относятся к WireGuard)", ErrInvalid)

// warpRegisterMasqueFn — точка подмены в тестах (в бою warp.RegisterMasqueHosts).
var warpRegisterMasqueFn = warp.RegisterMasqueHosts

// masqueOptions — параметры outbound'а masque из настроек warp.masque_* и общего warp.mtu.
func (c *Config) masqueOptions(tag string) warp.MasqueOptions {
	return warp.MasqueOptions{Tag: tag, Host: c.WarpMasqueHost, Port: c.WarpMasquePort, MTU: c.WarpMTU,
		VHTTP: c.WarpMasqueVHTTP, SNI: c.WarpMasqueSNI, IPv4Only: runtime.GOOS == "windows"}
}

// warpTransportAvailable: у выбираемого транспорта есть данные в аккаунте. Пустое значение (сброс на умолчание) не проверяется. Сам аккаунт
// при переключении не меняется: возврат с masque на wireguard (и обратно) ничего не теряет, а без данных транспорта WARP был бы выключен.
func (c *Core) warpTransportAvailable(v string) error {
	if v == "" {
		return nil
	}
	acc := c.cfg.WarpAccount
	if acc == nil {
		acc, _ = readWarpAccountFile(c.cfg.WarpAccountFile)
	}
	if acc == nil {
		return fmt.Errorf("%w: аккаунт WARP не настроен: сначала зарегистрируйте его", ErrInvalid)
	}
	if WarpTransportOf(v) == WarpTransportMasque && !acc.HasMasque() {
		return fmt.Errorf("%w: MASQUE-устройство не зарегистрировано (brodctl warp masque register)", ErrInvalid)
	}
	if WarpTransportOf(v) == WarpTransportWireGuard && !acc.HasWireGuard() {
		return fmt.Errorf("%w: в аккаунте нет данных WireGuard (есть только MASQUE): зарегистрируйте WARP обычным способом", ErrInvalid)
	}
	return nil
}

// readWarpAccountFile читает файл аккаунта без проверок содержимого; нет файла или он нечитаем — nil.
func readWarpAccountFile(path string) (*warp.Account, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var acc warp.Account
	if err := json.Unmarshal(b, &acc); err != nil {
		return nil, err
	}
	return &acc, nil
}

// WarpTransport — транспорт WARP, с которым создано ядро: wireguard | masque.
func (c *Core) WarpTransport() string { return WarpTransportOf(c.cfg.WarpTransport) }

// warpHasMasqueOnDisk: в файле аккаунта уже есть MASQUE-устройство (не зависит от выбранного транспорта).
func (c *Core) warpHasMasqueOnDisk() bool {
	if c.cfg.WarpAccount != nil {
		return c.cfg.WarpAccount.HasMasque()
	}
	acc, err := readWarpAccountFile(c.cfg.WarpAccountFile)
	return err == nil && acc.HasMasque()
}

// warpHasWireGuardOnDisk: в аккаунте есть данные WireGuard.
func (c *Core) warpHasWireGuardOnDisk() bool {
	if c.cfg.WarpAccount != nil {
		return c.cfg.WarpAccount.HasWireGuard()
	}
	acc, err := readWarpAccountFile(c.cfg.WarpAccountFile)
	return err == nil && acc.HasWireGuard()
}

// RegisterWarpMasque заводит отдельное MASQUE-устройство WARP (пути те же, что у RegisterWarpVia) и дописывает его в warp-account.json
// блоком masque: WireGuard-поля существующего аккаунта не меняются. Уже зарегистрированное MASQUE-устройство заменяется только при replace.
// Транспорт не переключается (настройка warp.transport), ядро не пересоздаётся: это делает вызывающий.
func (c *Core) RegisterWarpMasque(ctx context.Context, replace bool, proxyURL string) error {
	if !replace && c.warpHasMasqueOnDisk() {
		return fmt.Errorf("%w: MASQUE-устройство WARP уже зарегистрировано (заменить: replace)", ErrInvalid)
	}
	return c.registerSteps(ctx, proxyURL, func(ctx context.Context, hc *http.Client, extra []string) (error, error) {
		m, err := warpRegisterMasqueFn(ctx, hc, extra)
		if err != nil {
			return err, nil
		}
		if err := m.Validate(); err != nil { // ответ разобран, но ключи не годятся движку: не сохраняем негодное
			return nil, fmt.Errorf("%w: ответ регистрации MASQUE: %v", ErrWarpRegister, err)
		}
		acc, _ := readWarpAccountFile(c.cfg.WarpAccountFile)
		if acc == nil {
			acc = &warp.Account{}
		}
		acc.Masque = m
		return nil, c.writeWarpAccountFile(acc)
	})
}

// WarpMasqueProbe — итог пробы MASQUE: результат и параметры, с которыми она шла. Фактически выбранную версию HTTP (h3 или h2 при auto)
// движок наружу не отдаёт (нужна правка движка), поэтому при auto о ней говорит только подбор: он пробует h3 и h2 по отдельности.
type WarpMasqueProbe struct {
	Result prober.Result `json:"result"`
	VHTTP  string        `json:"vhttp"` // с чем шла проба: auto | h3 | h2
	SNI    string        `json:"sni,omitempty"`
	Host   string        `json:"host"`
	Port   uint16        `json:"port"`
	At     time.Time     `json:"at"`
}

// ProbeWarpMasque проверяет MASQUE-устройство отдельным пробным outbound'ом (рукопожатие и HTTPS через него), не трогая действующий
// транспорт: работает и при warp.transport=wireguard, и без перезапуска ядра. Параметры (SNI, vhttp, адрес) берутся из настроек
// warp.masque_*, то есть проверяется то, что получит ядро. При транспорте masque и работающем ядре это та же проверка, что ProbeWarp,
// но по отдельному соединению, то есть проверка «с нуля».
func (c *Core) ProbeWarpMasque(ctx context.Context) (prober.Result, error) {
	acc, err := c.masqueAccount()
	if err != nil {
		return prober.Result{}, err
	}
	o := c.cfg.masqueOptions("warp-masque-probe")
	res := c.probeMasque(ctx, acc, o)
	host, port := masqueTarget(acc, o)
	c.masqueMu.Lock()
	c.masqueLast = &WarpMasqueProbe{Result: res, VHTTP: firstNonEmptyStr(o.VHTTP, "auto"), SNI: o.SNI, Host: host, Port: port, At: c.cfg.Now()}
	c.masqueMu.Unlock()
	return res, nil
}

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// masqueAccount — аккаунт с MASQUE-данными (из конфига либо из файла).
func (c *Core) masqueAccount() (*warp.Account, error) {
	acc := c.cfg.WarpAccount
	if acc == nil {
		acc, _ = readWarpAccountFile(c.cfg.WarpAccountFile)
	}
	if acc == nil || !acc.HasMasque() {
		return nil, fmt.Errorf("%w: MASQUE не зарегистрирован (brodctl warp masque register)", ErrInvalid)
	}
	return acc, nil
}

// masqueTarget — адрес и порт, куда пойдёт соединение при заданных параметрах.
func masqueTarget(acc *warp.Account, o warp.MasqueOptions) (string, uint16) {
	host := firstNonEmptyStr(o.Host, acc.Masque.Host)
	port := o.Port
	if port == 0 {
		port = acc.Masque.Port
	}
	if port == 0 {
		port = warp.MasqueDefaultPort
	}
	return host, port
}

// probeMasque — одна проба отдельным соединением с заданными параметрами.
func (c *Core) probeMasque(ctx context.Context, acc *warp.Account, o warp.MasqueOptions) prober.Result {
	if c.cfg.WarpMasqueProbe != nil {
		return c.cfg.WarpMasqueProbe(ctx, acc, o)
	}
	raw, err := json.Marshal(acc.MasqueOutbound(o))
	if err != nil {
		return prober.Result{Level: 2, Class: prober.ClassOther, Detail: err.Error()}
	}
	pr, err := c.eng.NewOwnProbe(raw)
	if err != nil {
		return prober.Result{Level: 2, Class: prober.ClassOther, Detail: "не удалось создать MASQUE-соединение: " + warp.ShortErr(err)}
	}
	defer pr.Close()
	cctx, cancel := context.WithTimeout(ctx, c.cfg.HealthTimeout*4)
	defer cancel()
	return prober.L2(cctx, pr)
}

// ---- подбор: эндпоинт × SNI × версия HTTP ----

// Кандидаты подбора. Адреса эндпоинтов MASQUE Cloudflare: 162.159.198.2 (выдаётся при регистрации и в usque) и соседний 162.159.198.1 (его же
// использует тест движка); выдуманных адресов нет, свои добавляются полем Hosts. SNI: пусто (умолчание движка, www.cloudflare.com) и три
// имени из usque. Версия HTTP: h3 и h2 по отдельности, чтобы увидеть, что из них работает на этой сети (auto это h3 с откатом на h2).
var (
	masquePickHosts = []string{"162.159.198.1", "162.159.198.2"}
	masquePickSNIs  = []string{"", "consumer-masque.cloudflareclient.com", "consumer-masque-proxy.cloudflareclient.com", "zt-masque.cloudflareclient.com"}
	masquePickHTTP  = []string{"h3", "h2"}
)

const (
	masquePickTimeout  = 10 * time.Second
	masquePickParallel = 3
)

// WarpMasquePickOptions — параметры подбора MASQUE. Пустые списки — умолчания выше.
type WarpMasquePickOptions struct {
	Apply bool     // лучший сохранить в warp.masque_* (ядро пересоздаёт вызывающий)
	Hosts []string // дополнительные адреса эндпоинтов
	SNIs  []string // свой список SNI вместо умолчаний (пустая строка в нём — умолчание движка)
	HTTP  []string // свой список версий HTTP: h3, h2
}

// WarpMasqueCandidate — итог пробы одного сочетания.
type WarpMasqueCandidate struct {
	Host      string `json:"host"`
	SNI       string `json:"sni,omitempty"` // пусто: умолчание движка
	VHTTP     string `json:"vhttp"`
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latency_ms,omitempty"`
	Class     string `json:"class,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// WarpMasquePickResult — итог подбора: все кандидаты по качеству (рабочие по задержке, потом остальные) и применённое.
type WarpMasquePickResult struct {
	Candidates []WarpMasqueCandidate `json:"candidates"`
	Best       *WarpMasqueCandidate  `json:"best,omitempty"`
	Applied    bool                  `json:"applied"`
	H3OK       bool                  `json:"h3_ok"` // хотя бы один рабочий кандидат на h3
	H2OK       bool                  `json:"h2_ok"` // и на h2
	Settings   map[string]string     `json:"settings,omitempty"`
}

// PickWarpMasque перебирает эндпоинт × SNI × версию HTTP отдельными пробными соединениями (по masquePickParallel одновременно), ранжирует
// и по Apply записывает лучшее в настройки. Идёт долго: до минуты. Действующий транспорт не трогается. Версия auto записывается, если
// победил h3 (h3 с откатом на h2 надёжнее на сетях, где UDP то режут, то нет), иначе h2.
func (c *Core) PickWarpMasque(ctx context.Context, o WarpMasquePickOptions) (WarpMasquePickResult, error) {
	var res WarpMasquePickResult
	acc, err := c.masqueAccount()
	if err != nil {
		return res, err
	}
	hosts := dedupe(append(append([]string{}, masquePickHosts...), acc.Masque.Host))
	hosts = dedupe(append(hosts, o.Hosts...))
	for _, h := range hosts {
		if err := warpHostValue(h, "адрес MASQUE"); err != nil {
			return res, err
		}
	}
	snis := masquePickSNIs
	if len(o.SNIs) > 0 {
		snis = o.SNIs
	}
	for _, v := range snis {
		if err := warpMasqueSNISetting(v); err != nil {
			return res, err
		}
	}
	https := masquePickHTTP
	if len(o.HTTP) > 0 {
		https = o.HTTP
	}
	for _, v := range https {
		if v != "h3" && v != "h2" {
			return res, fmt.Errorf("%w: версия HTTP в подборе: h3 | h2", ErrInvalid)
		}
	}
	if !c.masquePicking.CompareAndSwap(false, true) {
		return res, fmt.Errorf("%w: подбор MASQUE уже идёт", ErrInvalid)
	}
	defer c.masquePicking.Store(false)

	port := acc.Masque.Port
	if c.cfg.WarpMasquePort != 0 {
		port = c.cfg.WarpMasquePort
	}
	var cands []WarpMasqueCandidate
	for _, h := range hosts {
		for _, sni := range snis {
			for _, v := range https {
				cands = append(cands, WarpMasqueCandidate{Host: h, SNI: sni, VHTTP: v})
			}
		}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, masquePickParallel)
	for i := range cands {
		wg.Add(1)
		sem <- struct{}{}
		go func(cd *WarpMasqueCandidate) {
			defer wg.Done()
			defer func() { <-sem }()
			if ctx.Err() != nil {
				cd.Class, cd.Detail = "other", "прервано"
				return
			}
			pctx, cancel := context.WithTimeout(ctx, masquePickTimeout)
			defer cancel()
			po := c.cfg.masqueOptions("warp-masque-pick")
			po.Host, po.Port, po.SNI, po.VHTTP = cd.Host, port, cd.SNI, cd.VHTTP
			r := c.probeMasque(pctx, acc, po)
			cd.OK, cd.LatencyMs, cd.Class, cd.Detail = r.OK, r.LatencyMs, string(r.Class), r.Detail
		}(&cands[i])
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return res, err
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.OK != b.OK {
			return a.OK
		}
		return a.OK && a.LatencyMs < b.LatencyMs
	})
	res.Candidates = cands
	for _, cd := range cands {
		if cd.OK {
			res.H3OK = res.H3OK || cd.VHTTP == "h3"
			res.H2OK = res.H2OK || cd.VHTTP == "h2"
		}
	}
	if len(cands) == 0 || !cands[0].OK {
		c.rememberMasquePick(res)
		return res, nil
	}
	best := cands[0]
	res.Best = &best
	vals := map[string]string{SetWarpMasqueSNI: best.SNI, SetWarpMasqueVHTTP: "h2", SetWarpMasqueHost: best.Host}
	if best.VHTTP == "h3" {
		vals[SetWarpMasqueVHTTP] = "auto"
	}
	if best.Host == acc.Masque.Host {
		vals[SetWarpMasqueHost] = "" // адрес из аккаунта: своё значение не нужно
	}
	res.Settings = vals
	if o.Apply {
		if err := c.SetWarpMasqueParams(vals); err != nil {
			return res, err
		}
		res.Applied = true
	}
	c.rememberMasquePick(res)
	return res, nil
}

func (c *Core) rememberMasquePick(r WarpMasquePickResult) {
	c.masqueMu.Lock()
	c.masqueLastPick = &r
	c.masqueMu.Unlock()
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// SetWarpMasqueParams задаёт сразу несколько параметров MASQUE (ключи warp.masque_*): все значения проверяются до записи. Пустое значение
// возвращает умолчание. Ядро пересоздаёт вызывающий.
func (c *Core) SetWarpMasqueParams(vals map[string]string) error {
	allowed := map[string]bool{}
	for _, k := range warpMasqueKeys {
		allowed[k] = true
	}
	for k, v := range vals {
		if !allowed[k] {
			return fmt.Errorf("%w: неизвестный параметр MASQUE %q", ErrInvalid, k)
		}
		if err := settingRules[k](v); err != nil {
			return err
		}
	}
	for k, v := range vals {
		if err := c.st.SetSetting(k, v); err != nil {
			return err
		}
	}
	return nil
}

// WarpMasqueInfo — что окно WARP показывает про MASQUE-устройство и последнюю пробу.
type WarpMasqueInfo struct {
	Registered bool                  `json:"registered"`
	Host       string                `json:"host,omitempty"`         // действующий адрес эндпоинта (настройка или аккаунт)
	Port       uint16                `json:"port,omitempty"`         // действующий порт
	VHTTP      string                `json:"vhttp"`                  // настроенный режим: auto | h3 | h2
	SNI        string                `json:"sni,omitempty"`          // настроенный SNI; пусто — умолчание движка
	Active     string                `json:"active_vhttp,omitempty"` // версия HTTP живого туннеля (h3 | h2); пусто — туннеля сейчас нет или движок без патча 0016
	AddrV4     string                `json:"addr_v4,omitempty"`
	Created    time.Time             `json:"created,omitempty"`
	LastProbe  *WarpMasqueProbe      `json:"last_probe,omitempty"`
	LastPick   *WarpMasquePickResult `json:"last_pick,omitempty"`
}

func (c *Core) warpMasqueInfo() WarpMasqueInfo {
	in := WarpMasqueInfo{VHTTP: firstNonEmptyStr(c.cfg.WarpMasqueVHTTP, "auto"), SNI: c.cfg.WarpMasqueSNI}
	acc, err := c.masqueAccount()
	if err == nil {
		in.Registered = true
		in.Host, in.Port = masqueTarget(acc, c.cfg.masqueOptions(""))
		in.AddrV4, in.Created = acc.Masque.AddrV4, acc.Masque.CreatedAt
	}
	if c.warpOn && WarpTransportOf(c.cfg.WarpTransport) == WarpTransportMasque {
		if out, ok := c.eng.OutboundManager().Outbound(OutWarp); ok {
			in.Active = activeVHTTPOf(out)
		}
	}
	c.masqueMu.Lock()
	in.LastProbe, in.LastPick = c.masqueLast, c.masqueLastPick
	c.masqueMu.Unlock()
	return in
}

// activeVHTTPOf спрашивает у outbound'а masque, на какой версии HTTP идёт живой туннель (патч движка 0016). Другие типы и движок без патча: "".
func activeVHTTPOf(out any) string {
	if a, ok := out.(interface{ ActiveVHTTP() string }); ok {
		return a.ActiveVHTTP()
	}
	return ""
}
