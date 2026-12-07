package core

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	"brod/engine"
)

func selfSignedCert(t *testing.T, host string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// dpiConn — «DPI»: смотрит каждое чтение отдельно (как простейший DPI без сборки потока) и рвёт соединение, если в одном куске имя целиком.
type dpiConn struct {
	net.Conn
	name []byte
	hit  *bool
}

func (c *dpiConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && bytes.Contains(p[:n], c.name) {
		*c.hit = true
		_ = c.Conn.Close()
		return 0, net.ErrClosed
	}
	return n, err
}

// startDPIServer — сервер TLS на loopback, который «блокирует» ClientHello с целым именем в одном TCP-куске; остальное отвечает 200.
func startDPIServer(t *testing.T, host string) (addr string, blocked func() int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	cert := selfSignedCert(t, host)
	count := make(chan struct{}, 1000)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				hit := false
				tc := tls.Server(&dpiConn{Conn: c, name: []byte(host), hit: &hit}, &tls.Config{Certificates: []tls.Certificate{cert}})
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				if err := tc.Handshake(); err != nil {
					if hit {
						count <- struct{}{}
					}
					return
				}
				_, _ = tc.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok"))
			}()
		}
	}()
	return ln.Addr().String(), func() int { return len(count) }
}

// Автоподбор находит разрез: сервер «режет» ClientHello с целым SNI, без обхода и с разрезом после первого байта домены не открываются,
// с разрезом внутри имени открываются; победитель определён, правило получает профиль.
func TestDesyncPickFindsSplit(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("временный движок: платформа без проверки")
	}
	const host = "blocked.example.com"
	addr, blocked := startDPIServer(t, host)
	env := desyncProbeEnv{
		target:  func(string) string { return addr },
		tlsConf: func(h string) *tls.Config { return &tls.Config{ServerName: h, InsecureSkipVerify: true} },
		timeout: 4 * time.Second,
	}
	pause := func(r DesyncRule) *DesyncRule {
		r.PauseMinMS, r.PauseMaxMS = 40, 40
		r.Profile = DesyncCustom
		return &r
	}
	tries := []desyncTry{
		{Name: "split-after-1", Title: "после первого байта", Rule: pause(DesyncRule{Split: []string{"1"}}), Apply: DesyncRule{Profile: DesyncCustom, Split: []string{"1"}, PauseMinMS: 40, PauseMaxMS: 40}},
		{Name: "split-in-name", Title: "внутри имени", Rule: pause(DesyncRule{Split: []string{"2", "sni_mid"}}), Apply: DesyncRule{Profile: DesyncCustom, Split: []string{"2", "sni_mid"}, PauseMinMS: 40, PauseMaxMS: 40}},
	}
	base, all, err := pickDesync(context.Background(), tries, []string{host}, env, nil)
	if err != nil {
		t.Fatal(err)
	}
	if base.OK != 0 || base.Total != 1 {
		t.Fatalf("без обхода сервер должен был рвать ClientHello: %+v", base)
	}
	if blocked() == 0 {
		t.Fatal("«DPI» ни разу не сработал на контроле: проба не проверяет то, что должна")
	}
	if len(all) != 2 || all[0].Name != "split-in-name" || all[0].OK != 1 || all[0].AvgMS <= 0 {
		t.Fatalf("победитель не тот: %+v", all)
	}
	if all[1].OK != 0 || all[1].Domains[0].Error == "" {
		t.Fatalf("разрез после первого байта не должен проходить, ошибка должна быть названа: %+v", all[1])
	}
	resp := buildDesyncResp("linux", []string{host}, base, all, 1)
	if resp.Best == nil || resp.Best.Name != "split-in-name" || len(resp.Results) != 1 || resp.Best.Rule == nil || resp.Best.Rule.Profile != DesyncCustom {
		t.Fatalf("ответ: %+v", resp)
	}
}

// Если контроль открывает всё, подбор не нужен: Best пуст, и записывать нечего.
func TestDesyncPickBaselineWorks(t *testing.T) {
	base := DesyncPickItem{Name: "none", OK: 2, Total: 2}
	all := []DesyncPickItem{{Name: "a", OK: 2, Total: 2, Rule: &DesyncRule{Profile: DesyncAuto, Preset: "split-sni"}}}
	r := buildDesyncResp("linux", []string{"a", "b"}, base, all, 0)
	if r.Best != nil || r.Note == "" {
		t.Fatalf("%+v", r)
	}
	// ничего не помогло
	r = buildDesyncResp("linux", nil, DesyncPickItem{Total: 2}, []DesyncPickItem{{Name: "a", Total: 2}}, 0)
	if r.Best != nil || r.Note == "" {
		t.Fatalf("%+v", r)
	}
}

func TestSortDesyncItems(t *testing.T) {
	items := []DesyncPickItem{{Name: "slow", OK: 2, AvgMS: 900}, {Name: "zero", OK: 0}, {Name: "fast", OK: 2, AvgMS: 100}, {Name: "one", OK: 1, AvgMS: 10}, {Name: "zero2", OK: 0}}
	sortDesyncItems(items)
	got := ""
	for _, it := range items {
		got += it.Name + " "
	}
	if got != "fast slow one zero zero2 " {
		t.Fatal(got)
	}
}

// Все наборы перебора проходят проверку Brod и принимаются движком; их имена уникальны; на Android из ложных пакетов только ttl (md5sig не предлагается).
func TestDesyncPickTriesValid(t *testing.T) {
	for _, goos := range []string{"linux", "windows", "android"} {
		names := map[string]bool{}
		for _, tr := range desyncPickTries(goos) {
			if names[tr.Name] {
				t.Fatalf("%s: повтор имени %s", goos, tr.Name)
			}
			names[tr.Name] = true
			if err := tr.Apply.validate(goos); err != nil {
				t.Fatalf("%s/%s: профиль для правила: %v", goos, tr.Name, err)
			}
			if goos == "android" && tr.Rule.Fooling != "" && tr.Rule.Fooling != "ttl" {
				t.Fatalf("android/%s: ложный пакет %s на Android не предлагается", tr.Name, tr.Rule.Fooling)
			}
			if goos != runtime.GOOS {
				continue
			}
			cfg, err := desyncProbeConfig(30000, tr.Rule, desyncProbeEnv{})
			if err != nil {
				t.Fatal(err)
			}
			if err := engine.ValidateConfig(cfg); err != nil {
				t.Fatalf("%s: движок не принял: %v\n%s", tr.Name, err, cfg)
			}
		}
	}
	if len(desyncPickTries("linux")) < 8 {
		t.Fatal("вариантов мало")
	}
}

func TestNormDesyncDomains(t *testing.T) {
	d, err := normDesyncDomains(nil)
	if err != nil || len(d) != len(DefaultDesyncProbeDomains) {
		t.Fatal(d, err)
	}
	d, err = normDesyncDomains([]string{" A.example.com,b.example.org ", "a.example.com"})
	if err != nil || len(d) != 2 || d[0] != "a.example.com" {
		t.Fatal(d, err)
	}
	if _, err := normDesyncDomains([]string{"не домен"}); err == nil {
		t.Fatal("мусор принят")
	}
	if _, err := normDesyncDomains([]string{"a.example.com,b.example.com,c.example.com,d.example.com,e.example.com,f.example.com,g.example.com"}); err == nil {
		t.Fatal("слишком много доменов")
	}
}

// Запись результата в правила: найденное правило шаблона получает профиль и теряет старые приёмы, без шаблона добавляются оба правила.
func TestApplyDesyncRule(t *testing.T) {
	c := startCore(t, t.TempDir())
	d := DesyncRule{Profile: DesyncAuto, Preset: "split-sni"}
	id, note, err := c.applyDesyncRule(d, "test")
	if err != nil || id == "" || note == "" {
		t.Fatal(id, note, err)
	}
	rs, _ := c.RouteRules()
	if len(rs) != 2 || rs[0].Action != ActionBlock || rs[1].Desync == nil || rs[1].Desync.Preset != "split-sni" || rs[1].ID != id {
		t.Fatalf("%+v", rs)
	}
	// шаблон со старым приёмом: приём снимается, профиль меняется, число правил то же
	rs[1].TLSSpoof = "www.cloudflare.com"
	rs[1].Desync = nil
	rs[1].Enabled = false
	if err := c.PutRouteRules(rs, "test"); err != nil {
		t.Fatal(err)
	}
	id2, note, err := c.applyDesyncRule(DesyncRule{Profile: DesyncCustom, Split: []string{"midsld"}}, "test")
	if err != nil || id2 != id || note == "" {
		t.Fatal(id2, note, err)
	}
	rs, _ = c.RouteRules()
	if len(rs) != 2 || rs[1].TLSSpoof != "" || rs[1].Desync == nil || rs[1].Desync.Profile != DesyncCustom || rs[1].Enabled {
		t.Fatalf("%+v", rs[1])
	}
}

func TestDesyncPickBusy(t *testing.T) {
	c := startCore(t, t.TempDir())
	c.desyncBusy.Store(true)
	if _, err := c.DesyncPick(context.Background(), DesyncPickReq{}, "t"); err != ErrDesyncPickBusy {
		t.Fatal(err)
	}
	c.desyncBusy.Store(false)
	if _, err := c.DesyncPick(context.Background(), DesyncPickReq{Top: -1}, "t"); err == nil {
		t.Fatal("top < 0 принят")
	}
}

// Тестовые домены: запрос перекрывает настройку, настройка перекрывает умолчание, плохое значение настройки не принимается.
func TestDesyncProbeDomainsSetting(t *testing.T) {
	for _, ok := range []string{"", "  ", "a.example.com", "a.example.com, b.example.org"} {
		if err := settingRules[SetDesyncProbeDomains](ok); err != nil {
			t.Fatalf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"не домен", "a.example.com,b", "a.example.com,b.example.com,c.example.com,d.example.com,e.example.com,f.example.com,g.example.com"} {
		if err := settingRules[SetDesyncProbeDomains](bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q принято: %v", bad, err)
		}
	}
	c := startCore(t, t.TempDir())
	d, err := c.desyncDomains(nil)
	if err != nil || len(d) != len(DefaultDesyncProbeDomains) || d[0] != "www.youtube.com" {
		t.Fatalf("по умолчанию: %v %v", d, err)
	}
	if err := c.SetSetting(SetDesyncProbeDomains, "x.example.com,y.example.com", "test"); err != nil {
		t.Fatal(err)
	}
	if d, _ := c.desyncDomains(nil); len(d) != 2 || d[0] != "x.example.com" {
		t.Fatalf("из настройки: %v", d)
	}
	if d, _ := c.desyncDomains([]string{"z.example.com"}); len(d) != 1 || d[0] != "z.example.com" {
		t.Fatalf("запрос должен перекрывать настройку: %v", d)
	}
	if s, _ := c.Settings(); s[SetDesyncProbeDomains] != "x.example.com,y.example.com" {
		t.Fatalf("настройка не видна в Settings: %v", s[SetDesyncProbeDomains])
	}
	if err := c.SetSetting(SetDesyncProbeDomains, "", "test"); err != nil {
		t.Fatal(err)
	}
	if d, _ := c.desyncDomains(nil); len(d) != len(DefaultDesyncProbeDomains) {
		t.Fatalf("после сброса: %v", d)
	}
}

// Порт резолвера попадает в конфиг временного движка (на Android это локальный DNS-прокси ядра), а вне Android прокси не используется.
func TestDesyncProbeConfigDNSPort(t *testing.T) {
	raw, err := desyncProbeConfig(30000, nil, desyncProbeEnv{localDNS: "127.0.0.1", localDNSPort: 5353})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"server_port":5353`) {
		t.Fatalf("нет порта резолвера: %s", raw)
	}
	if _, _, ok := androidDNSProxy("linux"); ok {
		t.Fatal("прокси вне Android")
	}
}

// Профиль, подобранный для сети, запоминается и при возвращении в сеть записывается в правило; в сети без записи правило не меняется.
func TestDesyncMemoPerNetwork(t *testing.T) {
	netID := "wifi:192.168.1.1"
	c := startCore(t, t.TempDir())
	c.cfg.NetID = func() string { return netID }
	home := DesyncRule{Profile: DesyncAuto, Preset: "split-sni"}
	if _, _, err := c.applyDesyncRule(home, "test"); err != nil {
		t.Fatal(err)
	}
	c.rememberDesync(home)
	if got, ok := c.rememberedDesync(netID); !ok || got.Preset != "split-sni" {
		t.Fatalf("профиль сети не запомнен: %+v %v", got, ok)
	}
	if _, ok := c.rememberedDesync("cell:25060"); ok {
		t.Fatal("у другой сети записи быть не должно")
	}
	// мобильная сеть: подобран другой профиль
	netID = "cell:25060"
	cell := DesyncRule{Profile: DesyncAuto, Preset: "disorder-midsld"}
	if _, _, err := c.applyDesyncRule(cell, "test"); err != nil {
		t.Fatal(err)
	}
	c.rememberDesync(cell)
	// вернулись на Wi-Fi: правило снова с домашним профилем
	netID = "wifi:192.168.1.1"
	c.applyRememberedDesync(netID)
	if cur, ok := c.currentDesyncRule(); !ok || cur.Preset != "split-sni" {
		t.Fatalf("после возврата в сеть правило: %+v %v", cur, ok)
	}
	// сеть без записи: правило остаётся прежним
	c.applyRememberedDesync("wifi:10.0.0.1")
	if cur, _ := c.currentDesyncRule(); cur.Preset != "split-sni" {
		t.Fatalf("в сети без записи правило изменилось: %+v", cur)
	}
	// ключ не содержит адреса шлюза
	if k := desyncMemoKey(netID); strings.Contains(k, "192") {
		t.Fatalf("адрес в ключе: %s", k)
	}
}
