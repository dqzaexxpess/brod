package core

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"brod/engine"
)

func TestParseDNSServers(t *testing.T) {
	got, err := parseDNSServers("1.1.1.1, https://dns.google/dns-query\n tls://9.9.9.9:853 udp://[2001:4860:4860::8888]:53 1.1.1.1 dns.quad9.net")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 {
		t.Fatalf("повтор 1.1.1.1 не убран или записей не столько: %v", got)
	}
	if got[3].Host != "2001:4860:4860::8888" || got[3].Port != 53 || got[2].Port != 853 || got[1].Path != "/dns-query" {
		t.Fatalf("разбор: %+v", got)
	}
	if l, err := parseDNSServers("  "); err != nil || l != nil {
		t.Fatalf("пусто: %v %v", l, err)
	}
}

func TestParseDNSServersInvalid(t *testing.T) {
	for _, v := range []string{"ftp://1.1.1.1", "1.1.1.1:99999", "1.1.1.1:x", "bad host!", "-a.com", "0.0.0.0", "udp://1.1.1.1/path", "https://", "[::1", "https://u@h", "https://h/a?b=1",
		"1.1.1.1 1.0.0.1 8.8.8.8 8.8.4.4 9.9.9.9 9.9.9.10 149.112.112.112 208.67.222.222 208.67.220.220"} {
		if _, err := parseDNSServers(v); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: ожидалась ErrInvalid, получено %v", v, err)
		}
	}
	if err := settingRules[SetDNSServers]("nonsense!!"); err == nil {
		t.Fatal("настройка не проверяет значение")
	}
}

func dnsOf(t *testing.T, tun TUNConfig) map[string]any {
	t.Helper()
	m, raw := tunCfg(t, tun)
	var c cfgMap
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	if err := engine.ValidateConfig([]byte(raw)); err != nil {
		t.Fatalf("движок отверг конфиг: %v\n%s", err, raw)
	}
	return m["dns"].(map[string]any)
}

func serverTags(d map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, s := range d["servers"].([]any) {
		o := s.(map[string]any)
		out[o["tag"].(string)] = o
	}
	return out
}

// По умолчанию конфиг DNS прежний: один DoH «remote» на 1.1.1.1, без групп.
func TestDNSServersDefaultUnchanged(t *testing.T) {
	d := dnsOf(t, TUNConfig{})
	tags := serverTags(d)
	if len(tags) != 2 || tags["remote"]["type"] != "https" || tags["remote"]["server"] != "1.1.1.1" {
		t.Fatalf("прежнее поведение изменилось: %v", d["servers"])
	}
}

func TestDNSServersSingleReplacesDefault(t *testing.T) {
	specs, _ := parseDNSServers("tls://9.9.9.9")
	tags := serverTags(dnsOf(t, TUNConfig{DNSServers: specs}))
	if len(tags) != 2 || tags["remote"]["type"] != "tls" || tags["remote"]["server"] != "9.9.9.9" || tags["remote"]["detour"] != OutActive {
		t.Fatalf("%v", tags)
	}
}

func TestDNSServersGroupParallel(t *testing.T) {
	specs, _ := parseDNSServers("1.1.1.1 https://dns.google/dns-query tls://9.9.9.9:853")
	d := dnsOf(t, TUNConfig{DNSServers: specs, Mode: ModeAll})
	tags := serverTags(d)
	g := tags["remote"]
	if g["type"] != "group" || g["mode"] != "parallel" || len(g["servers"].([]any)) != 3 {
		t.Fatalf("группа: %v", g)
	}
	if d["final"] != "remote" {
		t.Fatalf("final=%v", d["final"])
	}
	for _, tag := range []string{"remote-1", "remote-2", "remote-3"} {
		if tags[tag]["detour"] != OutActive {
			t.Fatalf("%s не через активный выход: %v", tag, tags[tag])
		}
	}
	if tags["remote-2"]["domain_resolver"] != "local" || tags["remote-1"]["domain_resolver"] != nil {
		t.Fatalf("domain_resolver: имя должно резолвиться в local, IP нет: %v %v", tags["remote-2"], tags["remote-1"])
	}
	raw, _ := json.Marshal(d)
	if !strings.Contains(string(raw), `"server_port":853`) {
		t.Fatalf("порт потерян: %s", raw)
	}
}

// FakeIP и группа живут вместе: fakeip-сервер не трогается.
func TestDNSServersGroupWithFakeIP(t *testing.T) {
	specs, _ := parseDNSServers("1.1.1.1 8.8.8.8")
	tags := serverTags(dnsOf(t, TUNConfig{DNSServers: specs, Mode: ModeAll, FakeIP: true}))
	if tags["fakeip"] == nil || tags["remote"]["type"] != "group" {
		t.Fatalf("%v", tags)
	}
}
