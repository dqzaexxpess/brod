package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/sagernet/sing-box/common/lxsniffguard"
)

func TestNormalizeOpener(t *testing.T) {
	for in, want := range map[string]string{"": "off", "off": "off", "auto": "auto", "on": "on", " ON ": "on"} {
		if got, ok := NormalizeOpener(in); !ok || got != want {
			t.Errorf("%q -> %q, %v", in, got, ok)
		}
	}
	if _, ok := NormalizeOpener("yes"); ok {
		t.Error("yes принято")
	}
}

func TestOpenerLXBlock(t *testing.T) {
	if OpenerLXBlock(OpenerOff) != nil || OpenerLXBlock("") != nil || OpenerLXBlock("x") != nil {
		t.Fatal("off не должен давать блока")
	}
	b, _ := json.Marshal(OpenerLXBlock(OpenerAuto))
	if string(b) != `{"sniff_guard":{"nodes":{"outbound_type":["hysteria2","tuic"]},"quic":{"method":"decoy_first_byte"}}}` {
		t.Fatalf("auto: %s", b)
	}
	b, _ = json.Marshal(OpenerLXBlock(OpenerOn))
	if string(b) != `{"sniff_guard":{"nodes":{"outbound_type":["hysteria2","tuic"]},"quic":{"detour_type":{"direct":"suspect"},"method":"decoy_first_byte"}}}` {
		t.Fatalf("on: %s", b)
	}
}

func TestOpenerCovers(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"type":"hysteria2"}`:                              true,
		`{"type":"hysteria2","obfs":{"type":"salamander"}}`: false,
		`{"type":"tuic"}`:                                   true,
		`{"type":"vless"}`:                                  false,
		`{"type":"wireguard"}`:                              false,
		`{"type":"hysteria"}`:                               false,
		`not json`:                                          false,
		`{"type":"hysteria2","obfs":{"type":"other","password":"x"}}`: true,
	} {
		if got := openerCovers([]byte(raw)); got != want {
			t.Errorf("%s: %v, ожидалось %v", raw, got, want)
		}
	}
}

// openerEngine запускает движок с блоком lx для режима mode. Без патча движка 0013 регистрировать узлы нечем: тест пропускается.
func openerEngine(t *testing.T, mode string) *Engine {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{"lx": OpenerLXBlock(mode)})
	if err != nil {
		t.Fatal(err)
	}
	e, err := NewFromJSON("error", cfg)
	if err != nil {
		t.Fatalf("движок с lx.sniff_guard не запустился: %v", err)
	}
	t.Cleanup(func() { _ = e.Close() })
	if !e.OpenerGuardPresent() {
		t.Fatal("охранник не создан при заданном lx.sniff_guard")
	}
	if !e.OpenerActive() {
		t.Skip("движок без патча lx 0013 (Guard.RegisterNode): регистрация узлов недоступна")
	}
	return e
}

func openerNode(e *Engine, tag string) *lxsniffguard.Node {
	return lxsniffguard.FromContext(e.ctx).Node(tag)
}

func TestOpenerOffHasNoGuard(t *testing.T) {
	e, err := NewFromJSON("error", []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.OpenerGuardPresent() || e.OpenerActive() {
		t.Fatal("без блока lx охранника быть не должно")
	}
	// узлы создаются как раньше
	raw := `{"type":"hysteria2","tag":"h","server":"127.0.0.1","server_port":9,"password":"x","tls":{"enabled":true,"server_name":"example.com","insecure":true}}`
	if _, err := e.Add([]byte(raw)); err != nil {
		t.Fatal(err)
	}
}

func TestOpenerRegistersNodes(t *testing.T) {
	for _, mode := range []string{OpenerAuto, OpenerOn} {
		t.Run(mode, func(t *testing.T) {
			e := openerEngine(t, mode)
			tls := `"tls":{"enabled":true,"server_name":"example.com","insecure":true}`
			add := func(raw string) string {
				tag, err := e.Add([]byte(raw))
				if err != nil {
					t.Fatalf("Add: %v", err)
				}
				return tag
			}
			hy := add(`{"type":"hysteria2","tag":"hy","server":"127.0.0.1","server_port":9,"password":"x",` + tls + `}`)
			tu := add(`{"type":"tuic","tag":"tu","server":"127.0.0.1","server_port":9,"uuid":"5b0e5c2e-0000-4000-8000-000000000001","password":"x",` + tls + `}`)
			sal := add(`{"type":"hysteria2","tag":"sal","server":"127.0.0.1","server_port":9,"password":"x","obfs":{"type":"salamander","password":"o"},` + tls + `}`)
			tr := add(`{"type":"trojan","tag":"tr","server":"127.0.0.1","server_port":9,"password":"x",` + tls + `}`)
			for tag, want := range map[string]bool{hy: true, tu: true, sal: false, tr: false} {
				if got := openerNode(e, tag) != nil; got != want {
					t.Errorf("узел %s охраняется: %v, ожидалось %v", tag, got, want)
				}
			}
			if err := e.Remove(hy); err != nil {
				t.Fatal(err)
			}
			if openerNode(e, hy) != nil {
				t.Error("после Remove узел остался в охраннике")
			}
			// проба: охраняется, пока жива, и снимается в Close
			p, err := e.NewProbe([]byte(`{"type":"hysteria2","server":"127.0.0.1","server_port":9,"password":"x",` + tls + `}`))
			if err != nil {
				t.Fatal(err)
			}
			probeTag := fmt.Sprintf("probe-%d", e.seq.Load())
			if openerNode(e, probeTag) == nil {
				t.Error("проба не охраняется")
			}
			p.Close()
			if openerNode(e, probeTag) != nil {
				t.Error("после Close пробы узел остался в охраннике")
			}
			// неудачное создание не оставляет регистрации
			if _, err := e.Add([]byte(`{"type":"hysteria2","tag":"bad","server":"127.0.0.1","server_port":9,"password":"x","tls":{"enabled":true,"alpn":5}}`)); err == nil {
				t.Error("ожидалась ошибка разбора")
			}
			if openerNode(e, "bad") != nil {
				t.Error("узел с ошибкой остался в охраннике")
			}
		})
	}
}

// firstDatagram слушает UDP и отдаёт первые датаграммы, пришедшие на порт.
func firstDatagrams(t *testing.T) (port int, got chan []byte) {
	t.Helper()
	ln, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got = make(chan []byte, 8)
	go func() {
		buf := make([]byte, 2048)
		for {
			n, _, err := ln.ReadFrom(buf)
			if err != nil {
				return
			}
			got <- append([]byte(nil), buf[:n]...)
		}
	}()
	return ln.LocalAddr().(*net.UDPAddr).Port, got
}

// Пакет-приманка уходит в сеть: в режиме on первая датаграмма рукопожатия hysteria2 в пробе — один нулевой байт, затем QUIC Initial.
func TestOpenerDecoyOnTheWire(t *testing.T) {
	e := openerEngine(t, OpenerOn)
	port, got := firstDatagrams(t)
	raw := fmt.Sprintf(`{"type":"hysteria2","server":"127.0.0.1","server_port":%d,"password":"x","tls":{"enabled":true,"server_name":"example.com","insecure":true}}`, port)
	p, err := e.NewProbe([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	go func() {
		c, err := p.DialContext(timeoutCtx(t, 3*time.Second), "tcp", "example.com:80")
		if err == nil {
			c.Close()
		}
	}()
	var first, second []byte
	select {
	case first = <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("датаграмм нет")
	}
	select {
	case second = <-got:
	case <-time.After(3 * time.Second):
		t.Fatal("после приманки не пришёл QUIC Initial")
	}
	if len(first) != 1 || first[0] != 0x00 {
		t.Fatalf("первая датаграмма: % x (ожидался один нулевой байт)", first)
	}
	if len(second) < 1200 || second[0]&0x80 == 0 {
		t.Fatalf("вторая датаграмма не QUIC Initial: %d байт, первый %#x", len(second), second[0])
	}
}

// В режиме auto прямой путь начинается чистым: приманки нет, первой уходит сам QUIC Initial.
func TestOpenerAutoNoDecoyFirst(t *testing.T) {
	e := openerEngine(t, OpenerAuto)
	port, got := firstDatagrams(t)
	raw := fmt.Sprintf(`{"type":"hysteria2","server":"127.0.0.1","server_port":%d,"password":"x","tls":{"enabled":true,"server_name":"example.com","insecure":true}}`, port)
	p, err := e.NewProbe([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	go func() {
		c, err := p.DialContext(timeoutCtx(t, 3*time.Second), "tcp", "example.com:80")
		if err == nil {
			c.Close()
		}
	}()
	select {
	case first := <-got:
		if len(first) < 1200 || first[0]&0x80 == 0 {
			t.Fatalf("первая датаграмма: %d байт, первый %#x (ожидался QUIC Initial)", len(first), first[0])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("датаграмм нет")
	}
}

func timeoutCtx(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func TestOpenerV2Modes(t *testing.T) {
	for _, m := range []string{OpenerAutoV2, OpenerOnV2} {
		if got, ok := NormalizeOpener(m); !ok || got != m {
			t.Fatalf("%s не принят: %q %v", m, got, ok)
		}
		b, _ := json.Marshal(OpenerLXBlock(m))
		if !strings.Contains(string(b), `"method":"decoy_quic_v2"`) {
			t.Fatalf("%s: метод не v2: %s", m, b)
		}
	}
	b, _ := json.Marshal(OpenerLXBlock(OpenerOnV2))
	if !strings.Contains(string(b), `"direct":"suspect"`) {
		t.Fatalf("on_v2 без suspect: %s", b)
	}
}
