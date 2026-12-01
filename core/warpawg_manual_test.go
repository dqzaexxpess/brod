package core

import (
	"errors"
	"os"
	"strings"
	"testing"

	"brod/warp"
)

// Ключи нулевые, фиктивные.
func manualAWGAccount() *warp.Account {
	return &warp.Account{PrivateKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", PeerPublicKey: "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=", AddrV4: "10.8.0.2"}
}

var manualAWGParams = map[string]string{"Jc": "4", "jmin": " 40 ", "jmax": "070", "s1": "15", "s2": "18", "h1": "5", "h2": "100-200", "h3": "7", "h4": "8", "i1": "<b 0xaa><r 8>", "i2": ""}

func TestSetWarpAWGSetAndClear(t *testing.T) {
	dir := t.TempDir()
	c := newCore(t, dir)
	defer c.Close()
	if err := c.saveWarpAccount(manualAWGAccount()); err != nil {
		t.Fatal(err)
	}
	if err := c.SetWarpAWG(manualAWGParams); err != nil {
		t.Fatal(err)
	}
	got, err := readWarpAccountFile(c.cfg.WarpAccountFile)
	if err != nil || got.PrivateKey != manualAWGAccount().PrivateKey {
		t.Fatalf("аккаунт испорчен: %+v %v", got, err)
	}
	want := map[string]string{"jc": "4", "jmin": "40", "jmax": "70", "s1": "15", "s2": "18", "h1": "5", "h2": "100-200", "h3": "7", "h4": "8", "i1": "<b 0xaa><r 8>"}
	if len(got.AWG) != len(want) {
		t.Fatalf("параметры: %v", got.AWG)
	}
	for k, v := range want {
		if got.AWG[k] != v {
			t.Errorf("%s = %q, ожидалось %q", k, got.AWG[k], v)
		}
	}
	// ядро после перезапуска отдаёт значения в состоянии
	c2 := newCore(t, dir)
	defer c2.Close()
	if st := c2.WarpState(); st.OwnAWG["jc"] != "4" || st.OwnAWG["h2"] != "100-200" {
		t.Fatalf("состояние: %v", st.OwnAWG)
	}
	// своя замена целиком: прежние параметры не остаются
	if err := c.SetWarpAWG(map[string]string{"jc": "2"}); err != nil {
		t.Fatal(err)
	}
	got, _ = readWarpAccountFile(c.cfg.WarpAccountFile)
	if len(got.AWG) != 1 || got.AWG["jc"] != "2" {
		t.Fatalf("после замены: %v", got.AWG)
	}
	// очистка: nil, пустая карта и карта из пустых значений
	for _, clr := range []map[string]string{nil, {}, {"jc": " ", "i1": ""}} {
		if err := c.SetWarpAWG(manualAWGParams); err != nil {
			t.Fatal(err)
		}
		if err := c.SetWarpAWG(clr); err != nil {
			t.Fatal(err)
		}
		got, _ = readWarpAccountFile(c.cfg.WarpAccountFile)
		if got.HasAWG() || got.PrivateKey == "" {
			t.Fatalf("очистка: %+v", got)
		}
	}
	if raw := mustRead(t, c.cfg.WarpAccountFile); strings.Contains(raw, `"awg"`) {
		t.Fatalf("пустой awg попал в файл: %s", raw)
	}
}

func TestSetWarpAWGKeepsMasque(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	acc := manualAWGAccount()
	acc.Masque = fakeMasque(t)
	if err := c.saveWarpAccount(acc); err != nil {
		t.Fatal(err)
	}
	if err := c.SetWarpAWG(map[string]string{"jc": "4"}); err != nil {
		t.Fatal(err)
	}
	got, _ := readWarpAccountFile(c.cfg.WarpAccountFile)
	if got.Masque == nil || got.AWG["jc"] != "4" {
		t.Fatalf("%+v", got)
	}
}

func TestSetWarpAWGValidation(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	if err := c.SetWarpAWG(map[string]string{"jc": "4"}); !errors.Is(err, ErrInvalid) { // аккаунта ещё нет
		t.Fatalf("без аккаунта: %v", err)
	}
	if err := c.saveWarpAccount(manualAWGAccount()); err != nil {
		t.Fatal(err)
	}
	if err := c.SetWarpAWG(map[string]string{"jc": "4"}); err != nil {
		t.Fatal(err)
	}
	secret := "<b 0xdeadbeefcafe>" + strings.Repeat("x", awgTestMaxI)
	for name, in := range map[string]map[string]string{
		"jc больше 256":  {"jc": "257"},
		"jmin не число":  {"jmin": "много"},
		"s3 больше 4096": {"s3": "4097"},
		"h1 не uint32":   {"h1": "4294967296"},
		"h2 наоборот":    {"h2": "9-3"},
		"h3 три части":   {"h3": "1-2-3"},
		"i1 слишком":     {"i1": secret},
		"неизвестный":    {"zz": "1"},
		"дубль":          {"jc": "1", "JC": "2"},
	} {
		err := c.SetWarpAWG(in)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.Contains(err.Error(), "deadbeef") {
			t.Errorf("%s: значение в тексте ошибки: %v", name, err)
		}
	}
	if err := c.SetWarpAWG(map[string]string{"jc": "300"}); err == nil || !strings.Contains(err.Error(), "Jc") {
		t.Fatalf("имя поля в ошибке: %v", err)
	}
	// после ошибок прежние параметры целы
	got, _ := readWarpAccountFile(c.cfg.WarpAccountFile)
	if got.AWG["jc"] != "4" || len(got.AWG) != 1 {
		t.Fatalf("ошибка испортила файл: %v", got.AWG)
	}
}

const awgTestMaxI = 4100

func TestSetWarpAWGMasqueOnly(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	if err := c.saveWarpAccount(&warp.Account{Masque: fakeMasque(t)}); err != nil {
		t.Fatal(err)
	}
	for _, in := range []map[string]string{{"jc": "4"}, nil} {
		err := c.SetWarpAWG(in)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "MASQUE") {
			t.Fatalf("только MASQUE: %v", err)
		}
	}
}

// Свои параметры доходят до endpoint'а и заменяют маску целиком, очистка возвращает маску.
func TestSetWarpAWGEndpointAndMask(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	if err := c.saveWarpAccount(manualAWGAccount()); err != nil {
		t.Fatal(err)
	}
	opt := warp.Options{Tag: "warp", Mask: "quic"}
	acc, _ := readWarpAccountFile(c.cfg.WarpAccountFile)
	if ep := acc.Endpoint(opt); ep["ib"] == nil && ep["ip"] == nil && ep["id"] == nil && ep["i1"] == nil {
		t.Fatalf("без своих параметров маска должна быть: %v", ep)
	}
	if err := c.SetWarpAWG(map[string]string{"jc": "4", "s1": "15", "i1": "<b 0xaa>"}); err != nil {
		t.Fatal(err)
	}
	acc, _ = readWarpAccountFile(c.cfg.WarpAccountFile)
	ep := acc.Endpoint(opt)
	if ep["jc"] != uint64(4) || ep["s1"] != uint64(15) || ep["i1"] != "<b 0xaa>" {
		t.Fatalf("параметры не дошли: %v", ep)
	}
	for _, k := range []string{"ip", "id", "ib", "s2", "jmin"} {
		if _, ok := ep[k]; ok {
			t.Errorf("маска просочилась: %s", k)
		}
	}
	if err := c.SetWarpAWG(nil); err != nil {
		t.Fatal(err)
	}
	acc, _ = readWarpAccountFile(c.cfg.WarpAccountFile)
	if acc.HasAWG() {
		t.Fatal("очистка не сработала")
	}
	if ep := acc.Endpoint(opt); ep["jc"] == uint64(4) || ep["i1"] == "<b 0xaa>" {
		t.Fatalf("после очистки остались свои параметры: %v", ep)
	}
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
