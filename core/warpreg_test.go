package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"brod/store"
	"brod/warp"
)

// подмена сетевой регистрации: фиксирует, каким путём вызвали (nil — напрямую, иначе по адресу прокси клиента), и хосты
type regCall struct {
	proxy string
	extra []string
}

func stubRegister(t *testing.T, fn func(c *http.Client) (*warp.Account, error)) *[]regCall {
	t.Helper()
	var calls []regCall
	old := warpRegisterFn
	warpRegisterFn = func(_ context.Context, c *http.Client, extra []string) (*warp.Account, error) {
		rc := regCall{extra: extra}
		if c != nil {
			if tr, ok := c.Transport.(*http.Transport); ok && tr.Proxy != nil {
				if u, err := tr.Proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: "x"}}); err == nil && u != nil {
					rc.proxy = u.Scheme + "://" + u.Host
				}
			}
		}
		calls = append(calls, rc)
		return fn(c)
	}
	t.Cleanup(func() { warpRegisterFn = old })
	return &calls
}

// Прямой путь закрыт — берётся прокси пользователя; дополнительные хосты из настройки уходят во все шаги.
func TestRegisterWarpViaUserProxy(t *testing.T) {
	dir := t.TempDir()
	c := newCore(t, dir)
	defer c.Close()
	if err := c.SetSetting(SetWarpRegHosts, "reg2.example.com", "user"); err != nil {
		t.Fatal(err)
	}
	calls := stubRegister(t, func(hc *http.Client) (*warp.Account, error) {
		if hc == nil {
			return nil, errors.New("api.cloudflareclient.com: таймаут")
		}
		return fakeWarp(), nil
	})
	if err := c.RegisterWarpVia(context.Background(), false, "socks5://u:s3cretpw@127.0.0.1:1080"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 2 || (*calls)[0].proxy != "" || (*calls)[1].proxy != "socks5://127.0.0.1:1080" || (*calls)[1].extra[0] != "reg2.example.com" {
		t.Fatalf("вызовы: %+v", *calls)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "warp-account.json"))
	if err != nil || !json.Valid(raw) {
		t.Fatalf("аккаунт не сохранён: %v", err)
	}
}

// Всё закрыто: ошибка с итогом по шагам, без активного узла так и сказано, пароль прокси не просачивается.
func TestRegisterWarpErrorSummary(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	stubRegister(t, func(hc *http.Client) (*warp.Account, error) {
		if hc == nil {
			return nil, errors.New("api.cloudflareclient.com: таймаут; api.cloudflareclient.com без SNI: соединение сброшено")
		}
		return nil, errors.New("прокси недоступен, пароль s3cretpw")
	})
	err := c.RegisterWarpVia(context.Background(), false, "socks5://u:s3cretpw@127.0.0.1:1080")
	if !errors.Is(err, ErrWarpRegister) {
		t.Fatalf("ждали ErrWarpRegister: %v", err)
	}
	s := err.Error()
	for _, want := range []string{"Напрямую: api.cloudflareclient.com: таймаут", "Через прокси: прокси недоступен", "Через узел: нет активного узла"} {
		if !strings.Contains(s, want) {
			t.Errorf("нет %q в %q", want, s)
		}
	}
	if strings.Contains(s, "s3cretpw") {
		t.Fatalf("пароль в ошибке: %s", s)
	}
	// без прокси: шаг помечен как не заданный
	err = c.RegisterWarpVia(context.Background(), false, "")
	if err == nil || !strings.Contains(err.Error(), "Через прокси: не задан") {
		t.Fatalf("без прокси: %v", err)
	}
}

// VPN выключен, активный узел выбран: шаг «через узел» не выполняется (запрос не уходит), в итоге понятное пояснение.
func TestRegisterWarpSkipsNodeStepWhenVPNOff(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	id := addNode(t, c, "regskip")
	c.mu.Lock()
	c.selected[store.ScopeActive] = id
	c.mu.Unlock()
	calls := stubRegister(t, func(*http.Client) (*warp.Account, error) { return nil, errors.New("таймаут") })
	err := c.RegisterWarpVia(context.Background(), false, "")
	if !errors.Is(err, ErrWarpRegister) {
		t.Fatalf("ждали ErrWarpRegister: %v", err)
	}
	if !strings.Contains(err.Error(), "Через узел: пропущено, VPN выключен") || strings.Contains(err.Error(), "нет активного узла") {
		t.Fatalf("пояснение: %v", err)
	}
	if len(*calls) != 1 { // только прямой путь: ни прокси, ни узла
		t.Fatalf("вызовы: %+v", *calls)
	}
	// с включённым VPN шаг выполняется
	c.cfg.TUN.Enabled = true
	*calls = nil
	err = c.RegisterWarpVia(context.Background(), false, "")
	if err == nil || !strings.Contains(err.Error(), "Через узел: таймаут") || len(*calls) != 2 {
		t.Fatalf("с VPN: %v, вызовы %d", err, len(*calls))
	}
}

func TestRegisterWarpBadProxyAndHostsSetting(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	calls := stubRegister(t, func(*http.Client) (*warp.Account, error) { return fakeWarp(), nil })
	if err := c.RegisterWarpVia(context.Background(), false, "ftp://h:1"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("схема: %v", err)
	}
	if len(*calls) != 0 {
		t.Fatal("с неверным прокси сеть не трогаем")
	}
	for _, bad := range []string{"https://a.example.com", "1.2.3.4", "a.example.com:443"} {
		if err := c.SetSetting(SetWarpRegHosts, bad, "user"); err == nil {
			t.Errorf("хост %q принят", bad)
		}
	}
}

const confFake = "[Interface]\nPrivateKey = AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\nAddress = 172.16.0.2/32, fd01::2/128\n[Peer]\nPublicKey = AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=\nEndpoint = engage.cloudflareclient.com:2408\n"

// Импорт текстом wg-quick: аккаунт собирается из .conf; мусор отклоняется без ключей в тексте ошибки.
func TestImportWarpFromConfText(t *testing.T) {
	dir := t.TempDir()
	c := newCore(t, dir)
	defer c.Close()
	if err := c.ImportWarp([]byte("просто текст"), false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("мусор: %v", err)
	}
	if err := c.ImportWarp([]byte("[Interface]\nPrivateKey = AAAA\nAddress = 1.1.1.1/32\n[Peer]\nPublicKey = x\n"), false); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "AAAA") {
		t.Fatalf("плохой ключ: %v", err)
	}
	if err := c.ImportWarp([]byte("\n  "+confFake), false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "warp-account.json"))
	if err != nil {
		t.Fatal(err)
	}
	var acc struct {
		PrivateKey string `json:"private_key"`
		AddrV4     string `json:"addr_v4"`
		AddrV6     string `json:"addr_v6"`
		Endpoint   string `json:"endpoint_host"`
	}
	if err := json.Unmarshal(raw, &acc); err != nil || acc.AddrV4 != "172.16.0.2" || acc.AddrV6 != "fd01::2" || acc.Endpoint != "engage.cloudflareclient.com:2408" || acc.PrivateKey == "" {
		t.Fatalf("аккаунт: %s %v", raw, err)
	}
}
