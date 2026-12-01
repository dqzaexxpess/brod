package core

import (
	"encoding/json"
	"errors"
	"testing"

	"brod/engine"
)

func TestQUICOpenerSettingValidation(t *testing.T) {
	for _, v := range []string{"off", "auto", "on"} {
		if err := settingRules[SetQUICOpener](v); err != nil {
			t.Errorf("%q отвергнуто: %v", v, err)
		}
	}
	for _, v := range []string{"", "ON", "1", "yes", "true", "auto "} {
		if err := settingRules[SetQUICOpener](v); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q должно быть отвергнуто, получено %v", v, err)
		}
	}
}

// Настройка видна в общем списке, по умолчанию off; запись переживает пересоздание ядра и попадает в конфиг движка, а конфиг проходит
// проверку движка (разбор опций и сборка без запуска).
func TestQUICOpenerSettingAndConfig(t *testing.T) {
	dir := t.TempDir()
	c := newCore(t, dir)
	s, err := c.Settings()
	if err != nil || s[SetQUICOpener] != "off" {
		t.Fatalf("по умолчанию %q, %v", s[SetQUICOpener], err)
	}
	raw, err := engineConfig(&c.cfg, "u", "p", nil)
	if err != nil {
		t.Fatal(err)
	}
	var off map[string]any
	if err := json.Unmarshal(raw, &off); err != nil || off["lx"] != nil {
		t.Fatalf("при off блока lx быть не должно: %v %v", off["lx"], err)
	}
	if err := c.SetSetting(SetQUICOpener, "maybe", "test"); err == nil {
		t.Fatal("недопустимое значение принято")
	}
	if err := c.SetSetting(SetQUICOpener, "on", "test"); err != nil {
		t.Fatal(err)
	}
	c.Close()

	for _, mode := range []string{"auto", "on"} {
		c2 := newCore(t, dir)
		if err := c2.SetSetting(SetQUICOpener, mode, "test"); err != nil {
			t.Fatal(err)
		}
		c2.Close()
		c3 := newCore(t, dir)
		if c3.cfg.QUICOpener != mode {
			t.Fatalf("после пересоздания ядра режим %q, ожидался %q", c3.cfg.QUICOpener, mode)
		}
		raw, err := engineConfig(&c3.cfg, "u", "p", nil)
		c3.Close()
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			LX struct {
				SniffGuard struct {
					QUIC struct {
						Method string `json:"method"`
					} `json:"quic"`
				} `json:"sniff_guard"`
			} `json:"lx"`
		}
		if err := json.Unmarshal(raw, &cfg); err != nil || cfg.LX.SniffGuard.QUIC.Method != "decoy_first_byte" {
			t.Fatalf("%s: блок lx в конфиге: %s (%v)", mode, raw, err)
		}
		if err := engine.ValidateConfig(raw); err != nil {
			t.Fatalf("%s: движок отклонил конфиг: %v", mode, err)
		}
	}
}

// То же с включённым TUN: baseCfg сам проверяет конфиг движком. Охранник не должен ни ломать сборку, ни менять остальные части конфига.
func TestQUICOpenerWithTUNConfig(t *testing.T) {
	plain := baseCfg(t, func(c *Config) { c.TUN = TUNConfig{Enabled: true, Mode: ModeAll, LocalDNS: "192.0.2.53"} })
	for _, mode := range []string{engine.OpenerAuto, engine.OpenerOn} {
		m := baseCfg(t, func(c *Config) {
			c.QUICOpener = mode
			c.TUN = TUNConfig{Enabled: true, Mode: ModeAll, LocalDNS: "192.0.2.53"}
		})
		if m["lx"] == nil {
			t.Fatalf("%s: блока lx нет", mode)
		}
		if plain["lx"] != nil {
			t.Fatal("без настройки блок lx есть")
		}
		delete(m, "lx")
		a, _ := json.Marshal(m["route"].(map[string]any)["rules"])
		b, _ := json.Marshal(plain["route"].(map[string]any)["rules"])
		if len(a) < 10 || string(a) != string(b) {
			t.Fatalf("%s: маршрут изменился:\n%s\n%s", mode, a, b)
		}
	}
}
