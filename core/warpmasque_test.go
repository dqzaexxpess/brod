package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"brod/aggregator"
	"brod/engine"
	"brod/prober"
	"brod/store"
	"brod/warp"
)

// fakeMasque — MASQUE-устройство с настоящими (сгенерированными в тесте) ключами P-256: движок разбирает их при создании outbound'а.
func fakeMasque(t *testing.T) *warp.MasqueAccount {
	t.Helper()
	priv, pub, err := warp.GenerateECKey()
	if err != nil {
		t.Fatal(err)
	}
	_, peer, _ := warp.GenerateECKey()
	return &warp.MasqueAccount{ID: "m1", Token: "tok", PrivateKey: priv, PublicKey: pub, PeerPublicKey: peer, AddrV4: "172.16.0.2", AddrV6: "fd01::2", Host: "192.0.2.10", Port: 443}
}

func masqueCfg(dir string, transport string, acc *warp.Account) Config {
	return Config{StateDir: dir, AppPort: nextPort(), LogLevel: "error", Manual: true, SeedSources: []aggregator.Source{}, WarpAccount: acc, WarpTransport: transport}
}

// Конфиг движка с masque проходит разбор движка (опции masque приняты так, как их пишет warp.MasqueOutbound).
func TestEngineConfigMasqueValidates(t *testing.T) {
	dir := t.TempDir()
	cfg := masqueCfg(dir, WarpTransportMasque, &warp.Account{Masque: fakeMasque(t)})
	_ = cfg.defaults()
	raw, err := engineConfig(&cfg, "u", "p", cfg.WarpAccount)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if _, ok := m["endpoints"]; ok {
		t.Fatal("при masque wireguard-endpoint не нужен")
	}
	found := false
	for _, o := range m["outbounds"].([]any) {
		if o.(map[string]any)["tag"] == OutWarp && o.(map[string]any)["type"] == "masque" {
			found = true
		}
	}
	if !found {
		t.Fatalf("нет outbound'а masque с тегом warp: %s", raw)
	}
	if err := engine.ValidateConfig(raw); err != nil {
		t.Fatalf("движок не принял конфиг: %v", err)
	}
}

// По умолчанию (transport пуст) конфиг прежний: wireguard-endpoint под тегом warp, без masque.
func TestEngineConfigDefaultStaysWireGuard(t *testing.T) {
	cfg := masqueCfg(t.TempDir(), "", fakeWarp())
	_ = cfg.defaults()
	raw, err := engineConfig(&cfg, "u", "p", cfg.WarpAccount)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"masque"`) || !strings.Contains(string(raw), `"endpoints"`) {
		t.Fatalf("умолчание изменилось: %s", raw)
	}
}

// Ядро с transport=masque: под тегом warp стоит outbound masque; цепочка (detour: warp) создаётся без правок цепочек.
func TestCoreMasqueTransportWarpTagAndChain(t *testing.T) {
	c, err := New(masqueCfg(t.TempDir(), WarpTransportMasque, &warp.Account{Masque: fakeMasque(t)}))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !c.warpOn || !c.eng.Has(OutWarp) {
		t.Fatalf("WARP не поднят: on=%v", c.warpOn)
	}
	p, err := c.eng.Existing(OutWarp)
	if err != nil || p.Out.Type() != "masque" {
		t.Fatalf("под тегом warp: %v %v", err, p)
	}
	rec := store.NodeRec{ID: "n1", Proto: "socks", Server: "192.0.2.1", Port: 1080, Opts: []byte(`{"type":"socks","server":"192.0.2.1","server_port":1080}`)}
	raw, err := outboundJSON(rec, "chain-n1", true)
	if err != nil || !strings.Contains(string(raw), `"detour":"warp"`) {
		t.Fatalf("detour: %s %v", raw, err)
	}
	if _, err := c.eng.Add(raw); err != nil {
		t.Fatalf("цепочка через masque-WARP: %v", err)
	}
	if _, err := c.WarpScan(context.Background(), WarpScanOptions{}); !errors.Is(err, errWarpMasqueOnly) {
		t.Fatalf("подбор профилей при masque: %v", err)
	}
	if _, err := c.WarpProfileConf(warp.ConfOptions{}); !errors.Is(err, errWarpMasqueOnly) {
		t.Fatalf("экспорт .conf при masque: %v", err)
	}
	if st := c.WarpState(); st.Transport != "masque" || !st.HasMasque || st.AddrV4 != "172.16.0.2" {
		t.Fatalf("состояние: %+v", st)
	}
}

// Выбран masque, а MASQUE-данных нет (только WireGuard-аккаунт): WARP выключен, а не молча WireGuard. И наоборот.
func TestCoreTransportWithoutItsData(t *testing.T) {
	c, err := New(masqueCfg(t.TempDir(), WarpTransportMasque, fakeWarp()))
	if err != nil {
		t.Fatal(err)
	}
	if c.warpOn || c.eng.Has(OutWarp) {
		t.Fatal("masque без данных: WARP должен быть выключен")
	}
	c.Close()
	c, err = New(masqueCfg(t.TempDir(), "", &warp.Account{Masque: fakeMasque(t)}))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.warpOn {
		t.Fatal("wireguard без WireGuard-данных: WARP должен быть выключен")
	}
}

// Регистрация MASQUE: WireGuard-поля прежнего аккаунта целы, файл 0600; повтор без replace отказывает; WG-замена блок masque не стирает.
func TestRegisterWarpMasqueKeepsWireGuard(t *testing.T) {
	dir := t.TempDir()
	c := newCore(t, dir)
	defer c.Close()
	file := filepath.Join(dir, "warp-account.json")
	wg := fakeWarp()
	if err := c.saveWarpAccount(wg); err != nil {
		t.Fatal(err)
	}
	m := fakeMasque(t)
	old := warpRegisterMasqueFn
	var calls int
	warpRegisterMasqueFn = func(_ context.Context, hc *http.Client, _ []string) (*warp.MasqueAccount, error) {
		calls++
		return m, nil
	}
	defer func() { warpRegisterMasqueFn = old }()
	if err := c.RegisterWarpMasque(context.Background(), false, ""); err != nil {
		t.Fatal(err)
	}
	acc, err := readWarpAccountFile(file)
	if err != nil || acc.PrivateKey != wg.PrivateKey || acc.PeerPublicKey != wg.PeerPublicKey || acc.Masque == nil || acc.Masque.ID != "m1" {
		t.Fatalf("аккаунт: %+v %v", acc, err)
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Fatalf("права %v", st.Mode().Perm())
	}
	if err := c.RegisterWarpMasque(context.Background(), false, ""); !errors.Is(err, ErrInvalid) || calls != 1 {
		t.Fatalf("повтор без replace: %v, вызовов %d", err, calls)
	}
	// замена WG-аккаунта сохраняет блок masque
	wg2 := fakeWarp()
	wg2.AddrV4 = "10.1.1.2"
	if err := c.saveWarpAccount(wg2); err != nil {
		t.Fatal(err)
	}
	acc, _ = readWarpAccountFile(file)
	if acc.AddrV4 != "10.1.1.2" || acc.Masque == nil || acc.Masque.ID != "m1" {
		t.Fatalf("после замены WG: %+v", acc)
	}
	// ядро читает старый формат (без masque) и новый
	if got, err := loadWarpAccount(&Config{WarpAccountFile: file}); err != nil || !got.HasWireGuard() || !got.HasMasque() {
		t.Fatalf("загрузка: %+v %v", got, err)
	}
}

// Только MASQUE (файла не было): аккаунт сохраняется и загружается; ошибка регистрации даёт итог по шагам, без секретов.
func TestRegisterWarpMasqueOnlyAndErrors(t *testing.T) {
	dir := t.TempDir()
	c := newCore(t, dir)
	defer c.Close()
	old := warpRegisterMasqueFn
	defer func() { warpRegisterMasqueFn = old }()
	warpRegisterMasqueFn = func(context.Context, *http.Client, []string) (*warp.MasqueAccount, error) {
		return nil, errors.New("api.cloudflareclient.com: смена ключа на MASQUE: ответ API: HTTP 403")
	}
	err := c.RegisterWarpMasque(context.Background(), false, "")
	if !errors.Is(err, ErrWarpRegister) || !strings.Contains(err.Error(), "Напрямую: api.cloudflareclient.com: смена ключа на MASQUE") || !strings.Contains(err.Error(), "Через прокси: не задан") {
		t.Fatalf("итог: %v", err)
	}
	if _, serr := os.Stat(filepath.Join(dir, "warp-account.json")); serr == nil {
		t.Fatal("при ошибке файл появляться не должен")
	}
	m := fakeMasque(t)
	warpRegisterMasqueFn = func(context.Context, *http.Client, []string) (*warp.MasqueAccount, error) { return m, nil }
	if err := c.RegisterWarpMasque(context.Background(), false, ""); err != nil {
		t.Fatal(err)
	}
	got, err := loadWarpAccount(&Config{WarpAccountFile: filepath.Join(dir, "warp-account.json")})
	if err != nil || got.HasWireGuard() || !got.HasMasque() {
		t.Fatalf("только MASQUE: %+v %v", got, err)
	}
	// негодные ключи в «ответе» не сохраняются
	os.Remove(filepath.Join(dir, "warp-account.json"))
	warpRegisterMasqueFn = func(context.Context, *http.Client, []string) (*warp.MasqueAccount, error) {
		b := *m
		b.PrivateKey = "не-ключ"
		return &b, nil
	}
	if err := c.RegisterWarpMasque(context.Background(), false, ""); err == nil {
		t.Fatal("негодный ключ принят")
	}
}

func TestProbeWarpMasqueStub(t *testing.T) {
	dir := t.TempDir()
	cfg := masqueCfg(dir, "", nil)
	cfg.WarpMasqueProbe = func(_ context.Context, acc *warp.Account, _ warp.MasqueOptions) prober.Result {
		return prober.Result{OK: true}
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.ProbeWarpMasque(context.Background()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("без регистрации: %v", err)
	}
	c.cfg.WarpAccount = &warp.Account{Masque: fakeMasque(t)}
	if r, err := c.ProbeWarpMasque(context.Background()); err != nil || !r.OK {
		t.Fatalf("проба: %v %+v", err, r)
	}
}

func TestWarpTransportSetting(t *testing.T) {
	for _, v := range []string{"", "wireguard", "masque"} {
		if err := warpTransportSetting(v); err != nil {
			t.Fatal(v, err)
		}
	}
	if err := warpTransportSetting("quic"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	var cfg Config
	applyWarpSettings(&cfg, func(k string) string {
		if k == SetWarpTransport {
			return "masque"
		}
		return ""
	})
	if cfg.WarpTransport != "masque" {
		t.Fatal(cfg.WarpTransport)
	}
}

func TestWarpMasqueSettingsValidation(t *testing.T) {
	ok := map[string][]string{
		SetWarpMasqueSNI:   {"", "consumer-masque.cloudflareclient.com", "www.cloudflare.com"},
		SetWarpMasqueVHTTP: {"", "auto", "h3", "h2"},
		SetWarpMasqueHost:  {"", "162.159.198.1", "masque.example.org", "2606:4700:103::1"},
		SetWarpMasquePort:  {"", "443", "8443", "65535"},
	}
	bad := map[string][]string{
		SetWarpMasqueSNI:   {"не хост", "a b"},
		SetWarpMasqueVHTTP: {"h4", "quic", "H3"},
		SetWarpMasqueHost:  {"http://x", "a/b"},
		SetWarpMasquePort:  {"0", "65536", "abc", "-1"},
	}
	for k, vs := range ok {
		for _, v := range vs {
			if err := settingRules[k](v); err != nil {
				t.Errorf("%s=%q: %v", k, v, err)
			}
		}
	}
	for k, vs := range bad {
		for _, v := range vs {
			if err := settingRules[k](v); !errors.Is(err, ErrInvalid) {
				t.Errorf("%s=%q принято: %v", k, v, err)
			}
		}
	}
	var cfg Config
	vals := map[string]string{SetWarpMasqueSNI: "zt-masque.cloudflareclient.com", SetWarpMasqueVHTTP: "h2", SetWarpMasqueHost: "162.159.198.1", SetWarpMasquePort: "8443"}
	applyWarpSettings(&cfg, func(k string) string { return vals[k] })
	if cfg.WarpMasqueSNI != vals[SetWarpMasqueSNI] || cfg.WarpMasqueVHTTP != "h2" || cfg.WarpMasqueHost != "162.159.198.1" || cfg.WarpMasquePort != 8443 {
		t.Fatalf("applyWarpSettings: %+v", cfg)
	}
}

// Параметры warp.masque_* попадают в outbound, и движок принимает их (tls.server_name, vhttp, server, server_port).
func TestEngineConfigMasqueParams(t *testing.T) {
	cfg := masqueCfg(t.TempDir(), WarpTransportMasque, &warp.Account{Masque: fakeMasque(t)})
	cfg.WarpMasqueSNI, cfg.WarpMasqueVHTTP, cfg.WarpMasqueHost, cfg.WarpMasquePort, cfg.WarpMTU = "consumer-masque.cloudflareclient.com", "h2", "162.159.198.1", 8443, 1350
	_ = cfg.defaults()
	raw, err := engineConfig(&cfg, "u", "p", cfg.WarpAccount)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	_ = json.Unmarshal(raw, &m)
	var ob map[string]any
	for _, o := range m.Outbounds {
		if o["tag"] == OutWarp {
			ob = o
		}
	}
	tls, _ := ob["tls"].(map[string]any)
	if ob["vhttp"] != "h2" || ob["server"] != "162.159.198.1" || ob["server_port"] != float64(8443) || ob["mtu"] != float64(1350) || tls["server_name"] != "consumer-masque.cloudflareclient.com" {
		t.Fatalf("outbound: %v", ob)
	}
	if err := engine.ValidateConfig(raw); err != nil {
		t.Fatalf("движок не принял параметры masque: %v", err)
	}
}

// Переключение транспорта проверяет наличие данных; возврат на wireguard аккаунт не меняет.
func TestSetSettingTransportNeedsData(t *testing.T) {
	both := fakeWarp()
	both.Masque = fakeMasque(t)
	c, err := New(masqueCfg(t.TempDir(), "", both))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, v := range []string{"masque", "wireguard", "masque", "wireguard", ""} {
		if err := c.SetSetting(SetWarpTransport, v, "user"); err != nil {
			t.Fatalf("%q: %v", v, err)
		}
	}
	if !both.HasWireGuard() || !both.HasMasque() {
		t.Fatal("аккаунт изменился при переключении")
	}
	wgOnly, err := New(masqueCfg(t.TempDir(), "", fakeWarp()))
	if err != nil {
		t.Fatal(err)
	}
	defer wgOnly.Close()
	if err := wgOnly.SetSetting(SetWarpTransport, "masque", "user"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "не зарегистрировано") {
		t.Fatalf("masque без устройства: %v", err)
	}
	if err := wgOnly.SetSetting(SetWarpTransport, "wireguard", "user"); err != nil {
		t.Fatal(err)
	}
	mOnly, err := New(masqueCfg(t.TempDir(), WarpTransportMasque, &warp.Account{Masque: fakeMasque(t)}))
	if err != nil {
		t.Fatal(err)
	}
	defer mOnly.Close()
	if err := mOnly.SetSetting(SetWarpTransport, "wireguard", "user"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("wireguard без данных WireGuard: %v", err)
	}
}

// Подбор: перебор эндпоинт × SNI × vhttp, рейтинг по задержке, применение лучшего, h3 победил — auto, адрес аккаунта не дублируется.
func TestPickWarpMasque(t *testing.T) {
	cfg := masqueCfg(t.TempDir(), "", &warp.Account{Masque: fakeMasque(t)})
	var mu sync.Mutex
	seen := map[string]bool{}
	cfg.WarpMasqueProbe = func(_ context.Context, acc *warp.Account, o warp.MasqueOptions) prober.Result {
		mu.Lock()
		seen[o.Host+"|"+o.SNI+"|"+o.VHTTP] = true
		mu.Unlock()
		if o.Host == "162.159.198.1" && o.SNI == "consumer-masque.cloudflareclient.com" && o.VHTTP == "h3" {
			return prober.Result{OK: true, LatencyMs: 120}
		}
		if o.VHTTP == "h2" && o.SNI == "" {
			return prober.Result{OK: true, LatencyMs: 300}
		}
		return prober.Result{Class: prober.ClassTLS, Detail: "нет"}
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	res, err := c.PickWarpMasque(context.Background(), WarpMasquePickOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// хосты: 2 известных + из аккаунта (192.0.2.10) = 3; SNI 4; vhttp 2
	if want := 3 * 4 * 2; len(res.Candidates) != want || len(seen) != want {
		t.Fatalf("кандидатов %d, проб %d, ждали %d", len(res.Candidates), len(seen), want)
	}
	if res.Best == nil || res.Best.Host != "162.159.198.1" || res.Best.VHTTP != "h3" || res.Best.LatencyMs != 120 || !res.H3OK || !res.H2OK {
		t.Fatalf("лучший: %+v", res.Best)
	}
	// рабочих четыре (h3 у одного сочетания и h2 без SNI у трёх хостов): они впереди, по возрастанию задержки
	for i, c := range res.Candidates {
		if c.OK != (i < 4) || (i > 0 && c.OK && c.LatencyMs < res.Candidates[i-1].LatencyMs) {
			t.Fatalf("порядок на %d: %+v", i, res.Candidates[:5])
		}
	}
	if res.Applied {
		t.Fatal("применено без apply")
	}
	if v, _, _ := c.st.Setting(SetWarpMasqueSNI); v != "" {
		t.Fatal("настройки изменены без apply")
	}
	res, err = c.PickWarpMasque(context.Background(), WarpMasquePickOptions{Apply: true})
	if err != nil || !res.Applied {
		t.Fatalf("apply: %v %+v", err, res)
	}
	get := func(k string) string { v, _, _ := c.st.Setting(k); return v }
	if get(SetWarpMasqueHost) != "162.159.198.1" || get(SetWarpMasqueSNI) != "consumer-masque.cloudflareclient.com" || get(SetWarpMasqueVHTTP) != "auto" {
		t.Fatalf("применено: %v", res.Settings)
	}
	if st := c.WarpState(); st.Masque.LastPick == nil || !st.Masque.Registered {
		t.Fatalf("состояние: %+v", st.Masque)
	}
	// всё мертво: лучшего нет, настройки не трогаем
	cfg2 := masqueCfg(t.TempDir(), "", &warp.Account{Masque: fakeMasque(t)})
	cfg2.WarpMasqueProbe = func(context.Context, *warp.Account, warp.MasqueOptions) prober.Result {
		return prober.Result{Class: prober.ClassTimeout}
	}
	c2, err := New(cfg2)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	res, err = c2.PickWarpMasque(context.Background(), WarpMasquePickOptions{Apply: true})
	if err != nil || res.Best != nil || res.Applied {
		t.Fatalf("мёртвая сеть: %v %+v", err, res)
	}
	// без регистрации и с негодными параметрами — отказ по-русски
	c3, _ := New(masqueCfg(t.TempDir(), "", nil))
	defer c3.Close()
	if _, err := c3.PickWarpMasque(context.Background(), WarpMasquePickOptions{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("без регистрации: %v", err)
	}
	if _, err := c.PickWarpMasque(context.Background(), WarpMasquePickOptions{HTTP: []string{"h9"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("негодный vhttp: %v", err)
	}
}

func TestSetWarpMasqueParams(t *testing.T) {
	c, err := New(masqueCfg(t.TempDir(), "", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetWarpMasqueParams(map[string]string{SetWarpMasqueVHTTP: "h2", SetWarpMasquePort: "0"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("порт 0: %v", err)
	}
	if v, _, _ := c.st.Setting(SetWarpMasqueVHTTP); v != "" {
		t.Fatal("часть значений записана при ошибке в другой")
	}
	if err := c.SetWarpMasqueParams(map[string]string{SetWarpEndpoint: "1.1.1.1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("чужой ключ: %v", err)
	}
	if err := c.SetWarpMasqueParams(map[string]string{SetWarpMasqueVHTTP: "h2", SetWarpMasqueSNI: "x.example"}); err != nil {
		t.Fatal(err)
	}
	if st := c.WarpState(); st.Manual[SetWarpMasqueVHTTP] != "h2" || st.Manual[SetWarpMasqueSNI] != "x.example" {
		t.Fatalf("состояние: %+v", st.Manual)
	}
}

type fakeActiveOut struct{ v string }

func (f fakeActiveOut) ActiveVHTTP() string { return f.v }

func TestActiveVHTTPOf(t *testing.T) {
	if got := activeVHTTPOf(fakeActiveOut{"h2"}); got != "h2" {
		t.Fatalf("h2: %q", got)
	}
	if got := activeVHTTPOf(struct{}{}); got != "" {
		t.Fatalf("без метода: %q", got)
	}
}
