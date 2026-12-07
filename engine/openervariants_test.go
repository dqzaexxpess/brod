package engine

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestOpenerVariantRoundTrip(t *testing.T) {
	for spec, want := range map[string]OpenerOptions{
		"off":           {Mode: OpenerOff},
		"on":            {Mode: OpenerOn},
		"on_v2:c3":      {Mode: OpenerOnV2, Count: 3},
		"on_v2:c2:l600": {Mode: OpenerOnV2, Count: 2, Length: 600},
		"auto_v2:t4":    {Mode: OpenerAutoV2, TTL: 4},
		"on:c3:t5":      {Mode: OpenerOn, Count: 3, TTL: 5},
		" ON_V2:l1000 ": {Mode: OpenerOnV2, Length: 1000},
	} {
		got, err := ParseOpenerVariant(spec)
		if err != nil || got != want {
			t.Fatalf("%q: %+v, %v (ожидалось %+v)", spec, got, err, want)
		}
		again, err := ParseOpenerVariant(got.String())
		if err != nil || again != got {
			t.Fatalf("%q: запись %q не возвращается обратно: %+v %v", spec, got.String(), again, err)
		}
	}
	for _, bad := range []string{"", "x", "off:c2", "on:l600", "on_v2:c0", "on_v2:c9", "on_v2:l31", "on_v2:l1473", "on_v2:t0", "on_v2:t256", "on_v2:z1", "on_v2:c", "on_v2:cx", "on_v2:"} {
		if _, err := ParseOpenerVariant(bad); err == nil {
			t.Errorf("%q принято", bad)
		}
	}
}

func TestParseOpenerVariants(t *testing.T) {
	def, err := ParseOpenerVariants("")
	if err != nil || len(def) != len(DefaultOpenerVariants()) {
		t.Fatalf("пустой список: %d, %v", len(def), err)
	}
	got, err := ParseOpenerVariants("on_v2, off,on_v2,,on:c2")
	if err != nil || len(got) != 3 || got[0].Mode != OpenerOnV2 || got[1].Mode != OpenerOff || got[2].Count != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := ParseOpenerVariants("on,bad"); err == nil {
		t.Fatal("плохой элемент принят")
	}
}

// Набор по умолчанию: без повторов, off первым (при равенстве выбирается более ранний), каждый вариант даёт конфиг, который принимает движок.
func TestDefaultOpenerVariantsAreValid(t *testing.T) {
	vs := DefaultOpenerVariants()
	if vs[0].Mode != OpenerOff {
		t.Fatal("off должен идти первым")
	}
	seen := map[string]bool{}
	var haveC, haveL, haveT bool
	for _, v := range vs {
		if seen[v.String()] {
			t.Fatalf("повтор %s", v)
		}
		seen[v.String()] = true
		haveC, haveL, haveT = haveC || v.Count > 0, haveL || v.Length > 0, haveT || v.TTL > 0
		if again, err := ParseOpenerVariant(v.String()); err != nil || again != v {
			t.Fatalf("%s не разбирается: %v", v, err)
		}
		raw, _ := json.Marshal(OpenerTestConfig(nil, v))
		if err := ValidateConfig(raw); err != nil {
			t.Errorf("%s: движок отклонил конфиг: %v\n%s", v, err, raw)
		}
	}
	if !haveC || !haveL || !haveT {
		t.Fatal("в наборе нет вариантов по числу, длине и TTL")
	}
}

func TestOpenerLXBlockOpts(t *testing.T) {
	j := func(o OpenerOptions) string { b, _ := json.Marshal(OpenerLXBlockOpts(o)); return string(b) }
	if got := j(OpenerOptions{Mode: OpenerOnV2, Count: 3, Length: 600, TTL: 4}); !strings.Contains(got, `"decoy_count":3`) || !strings.Contains(got, `"decoy_length":600`) || !strings.Contains(got, `"decoy_ttl":4`) {
		t.Fatalf("v2 с формой: %s", got)
	}
	// длина у decoy_first_byte движок отвергает: блок её не содержит
	if got := j(OpenerOptions{Mode: OpenerOn, Count: 2, Length: 600}); strings.Contains(got, "decoy_length") || !strings.Contains(got, `"decoy_count":2`) {
		t.Fatalf("on с длиной: %s", got)
	}
	// значения вне пределов отбрасываются, конфиг остаётся собираемым
	got := j(OpenerOptions{Mode: OpenerOnV2, Count: 99, Length: 5, TTL: 300})
	if strings.Contains(got, "decoy_count") || strings.Contains(got, "decoy_length") || strings.Contains(got, "decoy_ttl") {
		t.Fatalf("недопустимые значения попали в конфиг: %s", got)
	}
	// без формы блок прежний (совместимость с OpenerLXBlock)
	if j(OpenerOptions{Mode: OpenerAuto}) != `{"sniff_guard":{"nodes":{"outbound_type":["hysteria2","tuic"]},"quic":{"method":"decoy_first_byte"}}}` {
		t.Fatal("блок auto изменился")
	}
	if OpenerLXBlockOpts(OpenerOptions{Mode: OpenerOff, Count: 3}) != nil {
		t.Fatal("у off есть блок")
	}
}

func TestOpenerTestConfigKeepsBase(t *testing.T) {
	base := map[string]any{"log": map[string]any{"level": "error"}, "route": map[string]any{"auto_detect_interface": true}}
	cfg := OpenerTestConfig(base, OpenerOptions{Mode: OpenerOn})
	if cfg["route"] == nil || cfg["lx"] == nil || base["lx"] != nil {
		t.Fatalf("конфиг: %v, база изменена: %v", cfg, base)
	}
	if OpenerTestConfig(base, OpenerOptions{Mode: OpenerOff})["lx"] != nil {
		t.Fatal("у off блок lx")
	}
}

// Форма приманки доходит до сети: три датаграммы v2 по 600 байт с версией QUIC v2, затем настоящий Initial; TTL не мешает доставке по loopback.
func TestOpenerDecoyShapeOnTheWire(t *testing.T) {
	for _, tc := range []struct {
		o      OpenerOptions
		n, len int
	}{
		{OpenerOptions{Mode: OpenerOnV2, Count: 3, Length: 600}, 3, 600},
		{OpenerOptions{Mode: OpenerOnV2, Length: 1000, TTL: 4}, 1, 1000},
		{OpenerOptions{Mode: OpenerOn, Count: 2}, 2, 1},
		{OpenerOptions{Mode: OpenerOnInit, Count: 2}, 2, 1200},
		{OpenerOptions{Mode: OpenerOnInit, Length: 1300, TTL: 4}, 1, 1300},
	} {
		t.Run(tc.o.String(), func(t *testing.T) {
			cfg, _ := json.Marshal(OpenerTestConfig(nil, tc.o))
			e, err := NewFromJSON("error", cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()
			if !e.OpenerActive() {
				t.Skip("движок без патча lx 0013")
			}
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
			for i := 0; i < tc.n; i++ {
				select {
				case d := <-got:
					if len(d) != tc.len {
						t.Fatalf("приманка %d: %d байт, ожидалось %d", i, len(d), tc.len)
					}
					if tc.o.Mode == OpenerOnV2 && (d[0]&0xf0 != 0xd0 || d[1] != 0x6b || d[4] != 0xcf) {
						t.Fatalf("приманка %d не похожа на Initial QUIC v2: % x", i, d[:6])
					}
					if tc.o.Mode == OpenerOnInit && (d[0]&0xc0 != 0xc0 || d[1] != 0 || d[2] != 0 || d[3] != 0 || d[4] != 1) {
						t.Fatalf("приманка %d не похожа на Initial QUIC v1: % x", i, d[:6])
					}
					if tc.o.Mode == OpenerOn && d[0] != 0 {
						t.Fatalf("приманка %d: %#x вместо нулевого байта", i, d[0])
					}
				case <-time.After(3 * time.Second):
					t.Fatalf("приманки %d нет", i)
				}
			}
			select {
			case d := <-got:
				if len(d) < 1200 || d[0]&0x80 == 0 || d[1] == 0x6b {
					t.Fatalf("после приманок пришло не рукопожатие QUIC: %d байт, % x", len(d), d[:6])
				}
			case <-time.After(3 * time.Second):
				t.Fatal("после приманок не пришёл QUIC Initial")
			}
		})
	}
}

func TestOpenerInitModes(t *testing.T) {
	j := func(o OpenerOptions) string { b, _ := json.Marshal(OpenerLXBlockOpts(o)); return string(b) }
	if got := j(OpenerOptions{Mode: OpenerOnInit, Length: 1300}); !strings.Contains(got, `"method":"decoy_quic_initial"`) || !strings.Contains(got, `"decoy_length":1300`) {
		t.Fatalf("on_init: %s", got)
	}
	// у настоящего Initial длина не меньше 1200: меньшая отбрасывается, конфиг остаётся собираемым
	if got := j(OpenerOptions{Mode: OpenerOnInit, Length: 600}); strings.Contains(got, "decoy_length") {
		t.Fatalf("длина 600 у on_init попала в конфиг: %s", got)
	}
	if _, err := ParseOpenerVariant("on_init:l600"); err == nil {
		t.Fatal("on_init:l600 должен отклоняться")
	}
	o, err := ParseOpenerVariant("auto_init:c2:l1252:t4")
	if err != nil || o.String() != "auto_init:c2:l1252:t4" {
		t.Fatalf("auto_init: %v %v", o, err)
	}
}
