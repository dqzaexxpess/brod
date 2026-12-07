package core

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"brod/engine"
)

// Пресеты движка desync: каждый проходит проверку Brod и принимается движком (ValidateConfig собирается из work/src/lx с патчем 0015).
func TestDesyncPresetsAcceptedByEngine(t *testing.T) {
	for _, p := range desyncPresets {
		t.Run(p.Name, func(t *testing.T) {
			r := RouteRule{ID: "d", Enabled: true, Action: ActionDirect, Match: RouteMatch{DomainSuffix: []string{"example.org"}}, Desync: &DesyncRule{Profile: DesyncCustom}}
			*r.Desync = p.Rule
			if err := r.validate(); err != nil {
				t.Fatal(err)
			}
			_, raw := tunCfg(t, TUNConfig{Mode: ModeBlocked, UserRules: []RouteRule{r}})
			if err := engine.ValidateConfig([]byte(raw)); err != nil {
				t.Fatalf("движок не принял пресет %s: %v\n%s", p.Name, err, raw)
			}
			if !strings.Contains(raw, `"desync"`) {
				t.Fatal("desync не попал в конфиг")
			}
		})
	}
}

func TestDesyncProfiles(t *testing.T) {
	rule := func(d *DesyncRule) RouteRule {
		return RouteRule{ID: "d", Enabled: true, Action: ActionDirect, Match: RouteMatch{DomainSuffix: []string{"example.org"}}, Desync: d}
	}
	// off: поле остаётся в правиле, в движок не уходит
	off := rule(&DesyncRule{Profile: DesyncOff})
	if err := off.validate(); err != nil {
		t.Fatal(err)
	}
	if _, ok := off.routeObject()["desync"]; ok {
		t.Fatal("off попал в конфиг движка")
	}
	// auto без пресета: первый кандидат платформы
	auto := rule(&DesyncRule{Profile: DesyncAuto})
	if err := auto.validate(); err != nil {
		t.Fatal(err)
	}
	first := DesyncCandidates(runtime.GOOS)[0]
	got, _ := json.Marshal(auto.routeObject()["desync"])
	want, _ := json.Marshal(first.Rule.engineObject(runtime.GOOS))
	if string(got) != string(want) || len(got) < 3 {
		t.Fatalf("auto: %s, ожидался первый кандидат %s: %s", got, first.Name, want)
	}
	// auto с пресетом
	pinned := rule(&DesyncRule{Profile: DesyncAuto, Preset: "disorder-midsld"})
	if err := pinned.validate(); err != nil {
		t.Fatal(err)
	}
	if o, _ := pinned.routeObject()["desync"].(map[string]any); o["disorder"] != true {
		t.Fatalf("пресет disorder-midsld не развернулся: %v", o)
	}
	// отказы с понятным текстом
	for want, r := range map[string]RouteRule{
		"нужен off, auto или custom":   rule(&DesyncRule{Profile: "manual"}),
		"нет пресета":                  rule(&DesyncRule{Profile: DesyncAuto, Preset: "nope"}),
		"поля вручную не задаются":     rule(&DesyncRule{Profile: DesyncAuto, Split: []string{"3"}}),
		"только при профиле auto":      rule(&DesyncRule{Profile: DesyncCustom, Preset: "split-sni", Split: []string{"3"}}),
		"хотя бы разрез":               rule(&DesyncRule{Profile: DesyncCustom}),
		"точка разреза":                rule(&DesyncRule{Profile: DesyncCustom, Split: []string{"sni_middle"}}),
		"способ ложного пакета":        rule(&DesyncRule{Profile: DesyncCustom, Fooling: "ttl3"}),
		"TTL ложного пакета":           rule(&DesyncRule{Profile: DesyncCustom, Fooling: "ttl", FakeTTL: 300}),
		"TTL нужен только":             rule(&DesyncRule{Profile: DesyncCustom, Split: []string{"3"}, FakeTTL: 3}),
		"имя в ложном пакете задаётся": rule(&DesyncRule{Profile: DesyncCustom, Split: []string{"3"}, FakeSNI: "a.example.org"}),
		"имя в ложном пакете: нужно":   rule(&DesyncRule{Profile: DesyncCustom, Fooling: "ttl", FakeSNI: "не имя"}),
		"верхняя граница паузы":        rule(&DesyncRule{Profile: DesyncCustom, Split: []string{"3"}, PauseMinMS: 50, PauseMaxMS: 10}),
		"пауза от 0 до":                rule(&DesyncRule{Profile: DesyncCustom, Split: []string{"3"}, PauseMaxMS: 99999}),
		"только для действия direct":   {ID: "b", Enabled: true, Action: ActionBlock, Match: RouteMatch{DomainSuffix: []string{"example.org"}}, Desync: &DesyncRule{Profile: DesyncAuto}},
		"только для действия direct (": {ID: "p", Enabled: true, Action: ActionProxy, Match: RouteMatch{DomainSuffix: []string{"example.org"}}, Desync: &DesyncRule{Profile: DesyncAuto}},
		"заменяет дробление TLS":       {ID: "f", Enabled: true, Action: ActionDirect, TLSRecordFragment: true, Match: RouteMatch{DomainSuffix: []string{"example.org"}}, Desync: &DesyncRule{Profile: DesyncAuto}},
	} {
		err := r.validate()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ожидалась ошибка %q, получено %v", want, err)
		}
	}
}

// Кандидаты: безобидные первыми; Windows без ложного пакета, Android с fake-ttl (пробуется подбором), но без fake-md5sig (ядро решает).
func TestDesyncCandidates(t *testing.T) {
	for _, goos := range []string{"linux", "windows", "android", "darwin"} {
		c := DesyncCandidates(goos)
		if len(c) < 2 || c[0].Name != "split-sni" {
			t.Fatalf("%s: кандидаты %v", goos, c)
		}
		for _, p := range c {
			if p.Rule.Fooling != "" && goos != "linux" && !(goos == "android" && p.Rule.Fooling == "ttl") {
				t.Errorf("%s: пресет %s с ложным пакетом", goos, p.Name)
			}
		}
	}
	// auto без пресета на Android — первый кандидат, и он без ложного пакета, пока тот не проверен на устройстве
	if r := (&DesyncRule{Profile: DesyncAuto}).resolved("android"); r == nil || r.Fooling != "" || len(r.Split) == 0 {
		t.Fatalf("auto на Android: %+v", r)
	}
	names := map[string]bool{}
	for _, p := range DesyncCandidates("android") {
		names[p.Name] = true
	}
	if !names["split-sni"] || !names["disorder-midsld"] || !names["fake-ttl"] || names["fake-md5sig"] {
		t.Fatalf("кандидаты android: %v", names)
	}
	if len(desyncPresets) < 3 {
		t.Fatal("нужно хотя бы три пресета")
	}
	if n := len(DesyncCandidates("linux")); n != len(desyncPresets) {
		t.Fatalf("на linux доступны все пресеты, получено %d из %d", n, len(desyncPresets))
	}
}

func TestDesyncFakeModsAndOOB(t *testing.T) {
	ok := []DesyncRule{
		{Profile: DesyncCustom, Fooling: "ttl", FakeMods: []string{"rnd"}},
		{Profile: DesyncCustom, Split: []string{"sni_mid"}, Fooling: "ttl", FakeMods: []string{"RND", "rndsni"}},
		{Profile: DesyncCustom, Split: []string{"3"}, OOB: true},
	}
	for i := range ok {
		if err := ok[i].validate("linux"); err != nil {
			t.Errorf("случай %d: %v", i, err)
		}
	}
	bad := map[string]DesyncRule{
		"моды без ложного пакета": {Profile: DesyncCustom, Split: []string{"sni_mid"}, FakeMods: []string{"rnd"}},
		"неизвестный мод":         {Profile: DesyncCustom, Fooling: "ttl", FakeMods: []string{"dupsid"}},
		"повтор":                  {Profile: DesyncCustom, Fooling: "ttl", FakeMods: []string{"rnd", "rnd"}},
		"rndsni и fake_sni":       {Profile: DesyncCustom, Fooling: "ttl", FakeSNI: "www.example.com", FakeMods: []string{"rndsni"}},
	}
	for name, d := range bad {
		if err := d.validate("linux"); err == nil {
			t.Errorf("%s: ошибки нет", name)
		}
	}
	oob := DesyncRule{Profile: DesyncCustom, Split: []string{"3"}, OOB: true}
	if err := oob.validate("windows"); err == nil {
		t.Error("срочный байт на Windows должен отклоняться")
	}
	o := (&DesyncRule{Profile: DesyncCustom, Split: []string{"3"}, Fooling: "ttl", FakeMods: []string{"rnd"}, OOB: true}).engineObject("linux")
	if o["oob"] != true || len(o["fake_mods"].([]string)) != 1 {
		t.Errorf("в объект движка не попали fake_mods и oob: %v", o)
	}
	for _, name := range []string{"fake-ttl-rnd", "oob-sni"} {
		p, found := desyncPresetByName(name)
		if !found {
			t.Fatalf("нет пресета %s", name)
		}
		r := p.Rule
		if err := r.validate("linux"); err != nil {
			t.Errorf("пресет %s не проходит проверку: %v", name, err)
		}
		if len(DesyncCandidates("windows")) == 0 || func() bool {
			for _, c := range DesyncCandidates("windows") {
				if c.Name == name {
					return true
				}
			}
			return false
		}() {
			t.Errorf("пресет %s предлагается на Windows", name)
		}
	}
}
