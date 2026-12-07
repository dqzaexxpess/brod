package core

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"brod/engine"
	"brod/paths"
	"brod/prober"
	"brod/store"
	"brod/warp"
)

// SetViaWarp — настройка «проверять и подключать узлы цепочкой через WARP» (`detour: warp`). Помогает, когда узлы недоступны
// напрямую (прямой путь: живых 0,4–1%, через WARP на общих узлах ×2,6).
const SetViaWarp = "check.via_warp"

// WarpEnabled сообщает, настроен ли WARP.
func (c *Core) WarpEnabled() bool { return c.warpOn }

// viaWarp: включена ли цепочка через WARP (нужен настроенный аккаунт). По умолчанию включена (цепочка WARP → узел заметно
// увеличивает число живых узлов); явное «0» в настройках выключает.
func (c *Core) viaWarp() bool {
	if !c.warpOn {
		return false
	}
	if c.warpDown.Load() {
		return false // WARP не отвечает: цепочка через него оставила бы все узлы «мёртвыми» (см. warpLoop)
	}
	// значение держим в памяти: viaWarp зовут с каждого круга проверок (netKey), а чтение из базы при занятом единственном соединении
	// держало остановку ядра. Сбрасывается в SetSetting.
	switch c.viaWarpMem.Load() {
	case viaWarpOn:
		return true
	case viaWarpOff:
		return false
	}
	v, ok, err := c.st.Setting(SetViaWarp)
	on := !ok || v != "0"
	if err == nil {
		if on {
			c.viaWarpMem.Store(viaWarpOn)
		} else {
			c.viaWarpMem.Store(viaWarpOff)
		}
	}
	return on
}

// warpFastWindow и warpFastEvery: частые проверки WARP сразу после старта ядра.
const warpFastWindow = 2 * time.Minute

var warpFastEvery = 5 * time.Second

// warpColdGrace: сколько после создания ядра провалы проверки WARP не засчитываются, если на этой сети он недавно отвечал. Каждое включение и выключение
// VPN создаёт ядро заново, а туннель WARP начинается с нуля; первая проверка по холодному туннелю нередко проваливается, а ещё через несколько секунд тот же WARP отвечает. Два провала подряд отключают цепочку,
// и активный узел перерегистрировался бы напрямую, где живо лишь малая доля узлов: после каждого переключения VPN выходила бы «деградация». Если же WARP на сети
// не отвечал или не проверялся, действует обычное правило (два провала).
var warpColdGrace = 30 * time.Second

// warpMemo помнит по сети (и каталогу состояния), когда WARP последний раз отвечал и когда был признан упавшим. Живёт дольше ядра: ядро пересоздаётся
// при каждом переключении VPN, процесс остаётся.
var warpMemo = struct {
	sync.Mutex
	m map[string]warpMemoRec
}{m: map[string]warpMemoRec{}}

type warpMemoRec struct{ okAt, downAt time.Time }

// warpKnownGoodWindow: насколько свежим должен быть последний успех, чтобы холодный провал считался задержкой, а не поломкой.
const warpKnownGoodWindow = 30 * time.Minute

func (c *Core) warpMemoKey() string { return c.cfg.StateDir + "|" + c.cfg.NetID() }

func (c *Core) warpMemoSet(f func(*warpMemoRec)) {
	k := c.warpMemoKey()
	warpMemo.Lock()
	r := warpMemo.m[k]
	prev := r
	f(&r)
	warpMemo.m[k] = r
	warpMemo.Unlock()
	// на диск — чтобы запись пережила перезапуск brodd; успехи пишутся редко (проверка идёт каждые секунды), падение — сразу
	if r.downAt != prev.downAt || r.okAt.Sub(prev.okAt) >= warpMemoSaveEvery {
		go c.warpMemoSave(c.cfg.NetID(), r)
	}
}

// warpMemoSaveEvery: как часто запись об успехе WARP сохраняется в базу.
const warpMemoSaveEvery = 5 * time.Minute

// warpMemoSettingKey — ключ настройки с записью о WARP для сети (в базе только хэш идентификатора: он содержит адрес шлюза).
func warpMemoSettingKey(netID string) string {
	h := sha1.Sum([]byte(netID))
	return "warp.memo." + hex.EncodeToString(h[:6])
}

func (c *Core) warpMemoSave(netID string, r warpMemoRec) {
	if !warpNetUsable(netID) {
		return
	}
	_ = c.st.SetSetting(warpMemoSettingKey(netID), strconv.FormatInt(r.okAt.Unix(), 10)+","+strconv.FormatInt(r.downAt.Unix(), 10))
}

// warpMemoLoad читает сохранённую запись о WARP для сети (нулевая, если её нет или она не разобралась).
func (c *Core) warpMemoLoad(netID string) warpMemoRec {
	var r warpMemoRec
	v, ok, _ := c.st.Setting(warpMemoSettingKey(netID))
	if !ok {
		return r
	}
	a, b, found := strings.Cut(v, ",")
	if !found {
		return r
	}
	if sec, err := strconv.ParseInt(a, 10, 64); err == nil && sec > 0 {
		r.okAt = time.Unix(sec, 0)
	}
	if sec, err := strconv.ParseInt(b, 10, 64); err == nil && sec > 0 {
		r.downAt = time.Unix(sec, 0)
	}
	return r
}

// warpDownMemoWindow: насколько свежим должно быть падение WARP на сети, чтобы новое ядро (в том числе после перезапуска brodd) стартовало
// с отключённой цепочкой, не дожидаясь двух новых провалов.
const warpDownMemoWindow = time.Hour

// warpRestoreDown вызывается при старте ядра: если для этой сети записано падение WARP и после него успехов не было, цепочка стартует
// отключённой (включат её два успеха подряд в warpCheck). Иначе новое ядро первые секунды строит цепочку через мёртвый WARP, и узлы выглядят мёртвыми.
func (c *Core) warpRestoreDown() {
	if !c.warpOn {
		return
	}
	netID := c.cfg.NetID()
	if !warpNetUsable(netID) {
		return
	}
	k := c.warpMemoKey()
	warpMemo.Lock()
	r, have := warpMemo.m[k]
	if !have {
		warpMemo.Unlock()
		r = c.warpMemoLoad(netID)
		warpMemo.Lock()
		if cur, ok := warpMemo.m[k]; ok {
			r = cur
		} else if !r.okAt.IsZero() || !r.downAt.IsZero() {
			warpMemo.m[k] = r
		}
	}
	warpMemo.Unlock()
	if r.downAt.IsZero() || r.okAt.After(r.downAt) || time.Since(r.downAt) >= warpDownMemoWindow {
		return
	}
	if v, ok, _ := c.st.Setting(SetViaWarp); ok && v == "0" {
		return
	}
	c.warpDown.Store(true)
	log.Printf("WARP: на этой сети он не отвечал %d мин назад, цепочка стартует отключённой до двух успешных проверок", int(time.Since(r.downAt).Minutes()))
}

// warpDownMinutes: сколько полных минут WARP признан упавшим (0, если не упал или признак поставлен только что).
func (c *Core) warpDownMinutes() int {
	if !c.warpDown.Load() {
		return 0
	}
	warpMemo.Lock()
	r := warpMemo.m[c.warpMemoKey()]
	warpMemo.Unlock()
	if r.downAt.IsZero() {
		return 0
	}
	return int(time.Since(r.downAt).Minutes())
}

// warpKnownGood: на этой сети WARP недавно отвечал и с тех пор упавшим не признавался.
func (c *Core) warpKnownGood() bool {
	warpMemo.Lock()
	r := warpMemo.m[c.warpMemoKey()]
	warpMemo.Unlock()
	return !r.okAt.IsZero() && time.Since(r.okAt) < warpKnownGoodWindow && !r.downAt.After(r.okAt)
}

// warpColdAndKnownGood: ядро молодое, а на этой сети WARP недавно отвечал и с тех пор упавшим не признавался.
func (c *Core) warpColdAndKnownGood() bool {
	if time.Since(c.startedAt) >= warpColdGrace {
		return false
	}
	return c.warpKnownGood()
}

const (
	viaWarpUnknown int32 = iota
	viaWarpOn
	viaWarpOff
)

// warpLoop раз в WarpWatch проверяет сам WARP (рукопожатие и HTTPS через его endpoint). Пока цепочка включена, WARP — единственный путь ко всем
// узлам: если он перестал отвечать (например, сеть режет его UDP, `sendmsg: input/output error`), все узлы выглядят мёртвыми, а поиск
// альтернатив идёт тем же путём и пуст. Два провала подряд → цепочка отключается (активный узел перерегистрируется напрямую), два успеха подряд
// → включается снова. Настройка check.via_warp при этом не меняется: это временный обход, а не выбор пользователя.
func (c *Core) warpLoop(ctx context.Context) {
	// в первые warpFastWindow после старта WARP проверяется чаще (warpFastEvery): туннель холодный, и «упал» или «поднялся» выясняется за секунды,
	// а не за пару обычных периодов; цепочка не висит на мёртвом WARP, а восстановленный WARP возвращается в работу раньше
	started := time.Now()
	t := time.NewTicker(min(c.cfg.WarpWatch, warpFastEvery))
	defer t.Stop()
	last := time.Now()
	// первая проверка сразу после старта: новое ядро поднимает новый WireGuard-туннель, и его рукопожатие (на нестабильных сетях оно занимает
	// секунды) лучше начать до первого запроса пользователя; длительность пишется в журнал
	first := time.NewTimer(500 * time.Millisecond)
	defer first.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first.C:
			c.warpCheck(ctx)
			last = time.Now()
		case <-t.C:
			every := c.cfg.WarpWatch
			if time.Since(started) < warpFastWindow {
				every = min(every, warpFastEvery)
			}
			if time.Since(last) >= every {
				c.warpCheck(ctx)
				last = time.Now()
			}
		}
	}
}

func (c *Core) warpCheck(ctx context.Context) {
	if !c.warpOn {
		return
	}
	if v, ok, _ := c.st.Setting(SetViaWarp); ok && v == "0" { // пользователь выключил цепочку сам — следить не за чем
		c.warpFails, c.warpOKs = 0, 0
		c.warpDown.Store(false)
		return
	}
	p, err := c.eng.Existing(OutWarp)
	if err != nil {
		return
	}
	// Первая проверка после старта ядра идёт по ещё не согретому туннелю: на телефоне 3 из 5 запусков упёрлись в таймаут 6 с против ~450 мс
	// у остальных (повтор рукопожатия WireGuard наступает через 5 с). Окно шире, чтобы такой запуск не засчитывался в провал.
	limit := c.cfg.HealthTimeout * 2
	if !c.warpFirstLogged {
		limit = c.cfg.HealthTimeout * 4
	}
	cctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	live := c.cfg.WarpLiveness
	if live == nil {
		// потолок самой проверки равен окну (иначе окно шире L2Timeout=6 с ничего не давало: холодный туннель на LTE отвечает за 4–10 с)
		live = func(ctx context.Context, p *engine.Probe) prober.Result { return prober.L2Within(ctx, p, limit) }
	}
	t0 := time.Now()
	r := live(cctx, p)
	if ctx.Err() != nil || r.Class == prober.ClassCanceled {
		return
	}
	if !c.warpFirstLogged {
		c.warpFirstLogged = true
		log.Printf("WARP: первая проверка после старта ядра: ok=%v, %s, класс %q", r.OK, time.Since(t0).Round(10*time.Millisecond), r.Class)
		c.settleWarpTrial(r.OK)
	}
	c.warpChecked.Store(true)
	c.warpLastOK.Store(r.OK)
	if r.OK {
		c.warpMemoSet(func(m *warpMemoRec) { m.okAt = time.Now() })
		c.warpFails = 0
		if c.warpDown.Load() {
			c.warpOKs++
			if c.warpOKs >= 2 {
				c.warpOKs = 0
				c.warpDown.Store(false)
				c.bus.Publish(store.Event{Kind: EvWarpUp, Initiator: "auto", Detail: "WARP снова отвечает, цепочка включена для новых подключений"})
			}
		}
		return
	}
	c.warpOKs = 0
	if c.warpColdAndKnownGood() {
		return // холодный туннель на сети, где WARP только что работал: ждём рукопожатия, цепочку не трогаем
	}
	c.warpFails++
	if c.warpFails >= 2 && !c.warpDown.Load() {
		c.warpDown.Store(true)
		c.warpMemoSet(func(m *warpMemoRec) { m.downAt = time.Now() })
		c.bus.Publish(store.Event{Kind: EvWarpDown, Initiator: "auto", Detail: detail(map[string]any{"class": string(r.Class)})})
		c.rechainActive()
	}
}

// rechainActive перерегистрирует активный узел без цепочки через WARP: новый outbound под тегом с суффиксом «-d», switch переводится на него,
// прежний убирается. Если на прежний ещё что-то смотрит (цели), он остаётся в движке — это безвредно.
func (c *Core) rechainActive() {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.selected[store.ScopeActive]
	if id == "" || id == store.SelWarp || id == store.SelDirect {
		return
	}
	oldTag, ok := c.reg[id]
	if !ok {
		return
	}
	rec, err := c.st.Node(id)
	if err != nil || rec.Endpoint {
		return
	}
	newTag := NodeTag(id) + "-d"
	if oldTag == newTag {
		// узел уже перерегистрирован напрямую при прошлом падении WARP и обратно в цепочку не возвращался: обходить нечего
		// (раньше здесь шла повторная регистрация под тем же тегом и каждое падение WARP писало ошибку «duplicate outbound tag»)
		c.resetHealth()
		return
	}
	raw, err := c.nodeOutboundJSON(rec, newTag, false)
	if err != nil {
		return
	}
	if _, err := c.eng.Add(raw); err != nil {
		c.bus.Publish(store.Event{Kind: EvError, Initiator: "auto", Node: id, Detail: "обход WARP: " + err.Error()})
		return
	}
	if err := c.eng.SetSwitchTarget(OutActive, newTag); err != nil {
		_ = c.eng.Remove(newTag)
		c.bus.Publish(store.Event{Kind: EvError, Initiator: "auto", Node: id, Detail: "обход WARP: " + err.Error()})
		return
	}
	c.reg[id] = newTag
	c.noteRegSig(id, rec)
	_ = c.eng.Remove(oldTag)
	c.resetHealth() // отсчёт деградации — заново: прежние провалы были из-за WARP, а не узла
}

// netKey — ключ сети для истории проверок. Результаты «через WARP» и «напрямую» — разные измерения одной сети, их нельзя смешивать
// (узел, живой только через WARP, не должен выглядеть живым при прямом подключении).
func (c *Core) netKey() string {
	n := c.cfg.NetID()
	if c.viaWarp() {
		return n + "|warp"
	}
	return n
}

// probeOpts — опции узла для пробного outbound'а: при режиме через WARP добавляется detour (тот же код, что у боевого — P2).
func (c *Core) probeOpts(rec store.NodeRec) ([]byte, error) {
	if isChain(rec) {
		return c.nodeOutboundJSON(rec, "probe", c.viaWarp())
	}
	if !c.viaWarp() {
		return rec.Opts, nil
	}
	return outboundJSON(rec, "probe", true)
}

// ProbeWarp проверяет сам WARP: рукопожатие и HTTPS через endpoint (нестабильное рукопожатие у WARP — норма).
func (c *Core) ProbeWarp(ctx context.Context) (prober.Result, error) {
	if !c.warpOn {
		return prober.Result{}, fmt.Errorf("%w: WARP не настроен (нет файла аккаунта)", ErrInvalid)
	}
	p, err := c.eng.Existing(OutWarp)
	if err != nil {
		return prober.Result{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, c.cfg.HealthTimeout*4)
	defer cancel()
	return prober.L2(cctx, p), nil
}

// ---- ручная регистрация и импорт аккаунта WARP ----

// WarpRegisterTimeout — сколько ждать регистрацию целиком (прямой путь, прокси, активный узел).
const WarpRegisterTimeout = 90 * time.Second

// ErrWarpRegister — ни один путь регистрации не сработал (текст ошибки: итог по каждому шагу).
var ErrWarpRegister = errors.New("регистрация WARP не удалась")

// SetWarpRegHosts — дополнительные хосты API регистрации (DNS-имена через запятую); встроенный api.cloudflareclient.com пробуется первым.
const SetWarpRegHosts = "warp.reg_hosts"

func warpRegHostsSetting(v string) error {
	if _, err := warp.ParseRegHosts(v); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

// warpRegisterFn — точка подмены в тестах (в бою warp.RegisterHosts).
var warpRegisterFn = warp.RegisterHosts

// RegisterWarp создаёт аккаунт WARP без своего прокси (см. RegisterWarpVia).
func (c *Core) RegisterWarp(ctx context.Context, replace bool) error {
	return c.RegisterWarpVia(ctx, replace, "")
}

// RegisterWarpVia создаёт аккаунт WARP и сохраняет его в warp-account.json (права 0600). Пути по очереди: напрямую (все хосты API регистрации,
// у встроенного ещё и запасной путь без SNI), затем через прокси proxyURL (socks5/http, если задан), затем через вход приложений, то есть через
// активный узел, если он выбран и VPN включён (при выключенном VPN шаг пропускается с пояснением в итоге). Если ничего не вышло, ошибка содержит итог по каждому шагу. Настроенный WARP заменяется только при replace.
// Ядро собирается с аккаунтом при создании: после вызова демон пересоздаёт ядро (supervisor.Restart).
func (c *Core) RegisterWarpVia(ctx context.Context, replace bool, proxyURL string) error {
	if c.warpOn && !replace {
		return fmt.Errorf("%w: WARP уже настроен (заменить: replace)", ErrInvalid)
	}
	return c.registerSteps(ctx, proxyURL, func(ctx context.Context, hc *http.Client, extra []string) (error, error) {
		acc, err := warpRegisterFn(ctx, hc, extra)
		if err != nil {
			return err, nil
		}
		return nil, c.saveWarpAccount(acc)
	})
}

// registerSteps перебирает пути регистрации: напрямую (все хосты API, у встроенного ещё и запасной путь без SNI), через прокси proxyURL
// (socks5/http, если задан), через вход приложений, то есть через активный узел. attempt делает одну попытку по клиенту hc (nil — прямое
// соединение): первая ошибка — регистрации (идём к следующему пути), вторая — сохранения результата (на ней всё заканчивается: устройство
// уже заведено). Если ничего не вышло, ошибка содержит итог по каждому шагу.
func (c *Core) registerSteps(ctx context.Context, proxyURL string, attempt func(ctx context.Context, hc *http.Client, extra []string) (regErr, saveErr error)) error {
	proxyURL = strings.TrimSpace(proxyURL)
	var proxySecrets []string // логин и пароль прокси: в итог ошибки не попадают
	if u, err := url.Parse(proxyURL); err == nil && u.User != nil {
		pw, _ := u.User.Password()
		proxySecrets = []string{pw}
		if len(u.User.Username()) >= 4 { // короткий логин вроде «u» исказил бы весь текст
			proxySecrets = append(proxySecrets, u.User.Username())
		}
	}
	var pc *http.Client
	if proxyURL != "" {
		var err error
		if pc, err = warp.ProxyClient(proxyURL, 25*time.Second); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}
	var extra []string
	if v, ok, _ := c.st.Setting(SetWarpRegHosts); ok {
		extra, _ = warp.ParseRegHosts(v)
	}
	ctx, cancel := context.WithTimeout(ctx, WarpRegisterTimeout)
	defer cancel()
	sctx, sc := context.WithTimeout(ctx, 35*time.Second)
	derr, saveErr := attempt(sctx, nil, extra)
	sc()
	if derr == nil {
		return saveErr
	}
	steps := []string{"напрямую: " + redactMsg(derr.Error(), proxySecrets...)}

	if pc == nil {
		steps = append(steps, "через прокси: не задан")
	} else {
		pctx, pcancel := context.WithTimeout(ctx, 30*time.Second)
		err, saveErr := attempt(pctx, pc, extra)
		pcancel()
		if err == nil {
			return saveErr
		}
		steps = append(steps, "через прокси: "+redactMsg(err.Error(), proxySecrets...))
	}

	if st, serr := c.Status(); serr != nil || st.Active == nil {
		steps = append(steps, "через узел: нет активного узла")
	} else if !c.VPNEnabled() {
		// без VPN (TUN) выбранный узел трафик приложений не ведёт: шаг «через узел» выглядел бы как попытка, которой на деле нет
		steps = append(steps, "через узел: пропущено, VPN выключен (включите VPN, чтобы регистрация шла через выбранный узел)")
	} else {
		addr, user, pass := c.AppProxy()
		u := &url.URL{Scheme: "http", User: url.UserPassword(user, pass), Host: addr}
		hc := &http.Client{Timeout: 25 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(u), DisableKeepAlives: true}}
		nctx, ncancel := context.WithTimeout(ctx, 30*time.Second)
		err, saveErr := attempt(nctx, hc, extra)
		ncancel()
		if err == nil {
			return saveErr
		}
		steps = append(steps, "через узел: "+redactMsg(err.Error(), pass))
	}
	return fmt.Errorf("%w. %s", ErrWarpRegister, capitalizeSteps(steps))
}

// redactMsg прячет секрет (пароль прокси) в тексте итога, если он туда попал.
func redactMsg(s string, secrets ...string) string {
	for _, x := range secrets {
		if x != "" {
			s = strings.ReplaceAll(s, x, "***")
		}
	}
	return s
}

// capitalizeSteps склеивает шаги в предложения: «Напрямую: …. Через прокси: …. Через узел: ….»
func capitalizeSteps(steps []string) string {
	out := make([]string, len(steps))
	for i, s := range steps {
		r := []rune(s)
		if len(r) > 0 {
			r[0] = []rune(strings.ToUpper(string(r[0])))[0]
		}
		out[i] = string(r) + "."
	}
	return strings.Join(out, " ")
}

// ImportWarp сохраняет готовый аккаунт WARP: файл warp-account.json (от `warp register` или другого устройства) либо текст конфига
// wg-quick .conf (WARP от wgcf и подобных генераторов: PrivateKey, Address, PublicKey и Endpoint пира). Проверяет, что есть всё нужное для
// подключения; уже настроенный WARP заменяется только при replace.
func (c *Core) ImportWarp(raw []byte, replace bool) error {
	if c.warpOn && !replace {
		return fmt.Errorf("%w: WARP уже настроен (заменить: replace)", ErrInvalid)
	}
	var acc warp.Account
	if t := bytes.TrimSpace(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))); len(t) > 0 && t[0] != '{' {
		a, err := warp.ParseConf(string(t))
		if err != nil {
			return fmt.Errorf("%w: это не аккаунт WARP (ни JSON, ни конфиг wg-quick): %v", ErrInvalid, err)
		}
		acc = *a
	} else if err := json.Unmarshal(t, &acc); err != nil {
		return fmt.Errorf("%w: это не файл аккаунта WARP (%v)", ErrInvalid, err)
	}
	if err := acc.ValidateAWG(); err != nil {
		return fmt.Errorf("%w: параметры AmneziaWG: %v", ErrInvalid, err)
	}
	if !acc.HasWireGuard() && acc.Masque != nil { // аккаунт только с MASQUE-устройством
		if err := acc.Masque.Validate(); err != nil {
			return fmt.Errorf("%w: данные MASQUE: %v", ErrInvalid, err)
		}
		return c.saveWarpAccount(&acc)
	}
	if acc.PrivateKey == "" || acc.PeerPublicKey == "" || acc.AddrV4 == "" {
		return fmt.Errorf("%w: в аккаунте не хватает полей (нужны private_key, peer_public_key, addr_v4)", ErrInvalid)
	}
	for name, v := range map[string]string{"private_key": acc.PrivateKey, "peer_public_key": acc.PeerPublicKey} {
		if b, err := base64.StdEncoding.DecodeString(v); err != nil || len(b) != 32 {
			return fmt.Errorf("%w: %s — не ключ WireGuard (ожидается base64 из 32 байт)", ErrInvalid, name)
		}
	}
	return c.saveWarpAccount(&acc)
}

// saveWarpAccount пишет аккаунт атомарно: временный файл с правами 0600 и переименование (при обрыве прежний аккаунт цел).
func (c *Core) saveWarpAccount(acc *warp.Account) error {
	if acc.Masque == nil { // замена WireGuard-аккаунта не должна стирать зарегистрированное MASQUE-устройство
		if old, _ := readWarpAccountFile(c.cfg.WarpAccountFile); old != nil {
			cp := *acc
			cp.Masque = old.Masque
			acc = &cp
		}
	}
	return c.writeWarpAccountFile(acc)
}

// writeWarpAccountFile пишет файл как есть, без слияния.
func (c *Core) writeWarpAccountFile(acc *warp.Account) error {
	b, err := json.MarshalIndent(acc, "", " ")
	if err != nil {
		return err
	}
	tmp := c.cfg.WarpAccountFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	// Windows: ACL до переименования (DACL переезжает вместе с файлом), чтобы приватный ключ ни на миг не был читаем остальным пользователям
	if err := paths.HardenFile(tmp); err != nil {
		log.Printf("WARP: права на файл аккаунта: %v", err)
	}
	if err := os.Rename(tmp, c.cfg.WarpAccountFile); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
