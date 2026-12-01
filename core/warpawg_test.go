package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"brod/engine"
	"brod/prober"
	"brod/warp"
)

// Ключи фиктивные.
const awgTestConf = "[Interface]\nPrivateKey = AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\nAddress = 10.8.0.2/32\nJc = 3\nJmin = 10\nJmax = 50\nS1 = 15\nS2 = 18\nH1 = 11\nH2 = 22\nH3 = 33\nH4 = 44\nI1 = <b 0xaa><r 8>\n" +
	"[Peer]\nPublicKey = AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=\nEndpoint = 203.0.113.7:51820\n"

func awgTestAccount(t *testing.T) *warp.Account {
	t.Helper()
	a, err := warp.ParseConf(awgTestConf)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Свои параметры AWG заменяют маску целиком: warp.mask в конфиге движка не действует, а движок такой endpoint принимает.
func TestEngineConfigOwnAWGOverridesMask(t *testing.T) {
	for _, mask := range []string{"quic", "dns", "none", "stun"} {
		cfg := masqueCfg(t.TempDir(), "", awgTestAccount(t))
		cfg.WarpMask, cfg.WarpMaskHost = mask, "example.org"
		_ = cfg.defaults()
		raw, err := engineConfig(&cfg, "u", "p", cfg.WarpAccount)
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			Endpoints []map[string]any `json:"endpoints"`
		}
		if err := json.Unmarshal(raw, &m); err != nil || len(m.Endpoints) != 1 {
			t.Fatalf("mask=%s: %v %s", mask, err, raw)
		}
		ep := m.Endpoints[0]
		if ep["jc"] != float64(3) || ep["s1"] != float64(15) || ep["h4"] != float64(44) || ep["i1"] != "<b 0xaa><r 8>" || ep["jmax"] != float64(50) {
			t.Errorf("mask=%s: свои параметры не дошли: %v", mask, ep)
		}
		for _, k := range []string{"ip", "id", "ib"} {
			if _, ok := ep[k]; ok {
				t.Errorf("mask=%s: маска просочилась (%s)", mask, k)
			}
		}
		if err := engine.ValidateConfig(raw); err != nil {
			t.Fatalf("mask=%s: движок не принял конфиг: %v", mask, err)
		}
	}
}

func TestImportWarpConfKeepsAWG(t *testing.T) {
	dir := t.TempDir()
	c := newCore(t, dir)
	defer c.Close()
	if err := c.ImportWarp([]byte(awgTestConf), false); err != nil {
		t.Fatal(err)
	}
	got, err := readWarpAccountFile(c.cfg.WarpAccountFile)
	if err != nil || got == nil || got.AWG["jc"] != "3" || got.AWG["i1"] != "<b 0xaa><r 8>" || got.AWG["h4"] != "44" {
		t.Fatalf("параметры не сохранены в файле: %+v %v", got, err)
	}
	// после перезапуска ядра окно видит свой профиль
	c2 := newCore(t, dir)
	defer c2.Close()
	if st := c2.WarpState(); st.OwnAWG["jc"] != "3" || st.OwnAWG["s2"] != "18" {
		t.Fatalf("состояние: %+v", st.OwnAWG)
	}
	// действующий профиль берёт сервер из .conf, пока ничего не задано вручную
	if p := c2.profileOf(); p.Endpoint != "203.0.113.7" || p.Port != 51820 {
		t.Fatalf("profileOf: %v", p)
	}
	// ручной JSON с мусором в awg отклоняется до записи
	bad := []byte(`{"private_key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","peer_public_key":"AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=","addr_v4":"10.8.0.2","awg":{"jc":"много"}}`)
	if err := c2.ImportWarp(bad, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("плохой awg: %v", err)
	}
	// аккаунт без своих параметров состояния OwnAWG не даёт
	if err := c2.ImportWarp([]byte(strings.Replace(strings.Replace(awgTestConf, "Jc = 3\n", "", 1), "I1 = <b 0xaa><r 8>\n", "", 1)), true); err != nil {
		t.Fatal(err)
	}
}

// Подбор для аккаунта со своим профилем перебирает адрес и порт, а не три копии одного списка (quic, dns, none), и не меняет маску профиля.
func TestWarpScanOwnAWGSingleMask(t *testing.T) {
	var mu sync.Mutex
	seen := map[WarpProfile]bool{}
	c, _ := scanCore(t, func(p WarpProfile) prober.Result {
		mu.Lock()
		seen[p] = true
		mu.Unlock()
		return prober.Result{Class: prober.ClassTimeout}
	})
	c.warpAcc = awgTestAccount(t)
	cur := c.profileOf()
	if cur.Endpoint != "203.0.113.7" || cur.Port != 51820 {
		t.Fatalf("первым пробуется сервер профиля: %v", cur)
	}
	res, err := c.WarpScan(context.Background(), WarpScanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	masks := map[string]bool{}
	hp := map[[2]any]int{}
	for _, r := range res {
		masks[r.Profile.Mask] = true
		hp[[2]any{r.Profile.Endpoint, r.Profile.Port}]++
	}
	if len(masks) != 1 {
		t.Fatalf("маска у кандидатов должна быть одна: %v", masks)
	}
	for k, n := range hp {
		if n != 1 {
			t.Fatalf("%v пробуется %d раз", k, n)
		}
	}
	if res[0].Profile != cur {
		t.Fatalf("первый кандидат: %v", res[0].Profile)
	}
}
