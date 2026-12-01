package cli_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"brod/core"
	"brod/engine"
	"brod/store"
)

func hy2(t *testing.T, e *env, key string) string {
	id := store.NodeID(key)
	opts := `{"type":"hysteria2","server":"` + key + `.example","server_port":443,"password":"x","tls":{"enabled":true,"server_name":"example.com"}}`
	if err := e.c.Store().UpsertNodes("src", time.Now().UnixNano(), []store.NodeRec{{ID: id, Class: "hysteria2/tcp/tls", Proto: "hysteria2",
		Server: key + ".example", Port: 443, Opts: []byte(opts)}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	return id
}

// QUIC режется по v1 и по приманке в один байт; v2 с тремя приманками проходит. Команда печатает таблицу и итог, -apply записывает настройки.
func TestQUICTestCommand(t *testing.T) {
	e := setupWith(t, func(c *core.Config) {
		c.QUICAttempt = func(_ context.Context, v engine.OpenerOptions, _ store.NodeRec, _ time.Duration) core.QUICAttempt {
			if v.Mode == engine.OpenerOnV2 && v.Count == 3 {
				return core.QUICAttempt{OK: true, Ms: 340}
			}
			return core.QUICAttempt{Class: "timeout"}
		}
	})
	hy2(t, e, "alpha")
	out := e.must(t, "quic", "test", "-modes", "off,on,on_v2,on_v2:c3", "-repeats", "1")
	for _, want := range []string{"ВАРИАНТ", "РЕЗУЛЬТАТ", "off", "не работает", "timeout", "on_v2:c3", "РАБОТАЕТ", "340 мс", "1 из 1", "alpha.example:443", "brodctl quic apply on_v2:c3"} {
		if !strings.Contains(out, want) {
			t.Errorf("в выводе нет %q:\n%s", want, out)
		}
	}
	if s, _ := e.c.Settings(); s["quic.opener"] != "off" {
		t.Fatal("замер без -apply изменил настройки")
	}
	// -json
	var rep struct {
		Best string `json:"best"`
		Rows []any  `json:"rows"`
	}
	if err := json.Unmarshal([]byte(e.must(t, "--json", "quic", "test", "-modes", "off,on_v2:c3", "-repeats", "1")), &rep); err != nil || rep.Best != "on_v2:c3" || len(rep.Rows) != 2 {
		t.Fatalf("json: %+v %v", rep, err)
	}
	// -apply
	out = e.must(t, "quic", "test", "-modes", "off,on_v2:c3:t4", "-repeats", "1", "-apply")
	if !strings.Contains(out, "применено: quic.opener=on_v2 quic.opener_count=3") {
		t.Fatalf("apply: %s", out)
	}
	s, _ := e.c.Settings()
	if s["quic.opener"] != "on_v2" || s["quic.opener_count"] != "3" || s["quic.opener_ttl"] != "4" || s["quic.opener_len"] != "0" {
		t.Fatalf("настройки после -apply: %v", s)
	}
	// quic apply: возврат на off
	e.must(t, "quic", "apply", "off")
	if s, _ := e.c.Settings(); s["quic.opener"] != "off" || s["quic.opener_count"] != "0" {
		t.Fatalf("после apply off: %v", s)
	}
	// ошибки
	if code, _, errs := e.run("quic", "test", "-modes", "on:l600"); code != 1 || !strings.Contains(errs, "длина") {
		t.Fatalf("плохой вариант: %d %s", code, errs)
	}
	if code, _, _ := e.run("quic", "test", "-node", store.NodeID("zzz")[:8]); code != 1 {
		t.Fatalf("несуществующий узел: %d", code)
	}
	if code, _, _ := e.run("quic"); code != 2 {
		t.Fatalf("без подкоманды: %d", code)
	}
}

// Ничего не прошло: код возврата 1 с -apply, без него таблица и пояснение.
func TestQUICTestCommandNothingWorks(t *testing.T) {
	e := setupWith(t, func(c *core.Config) {
		c.QUICAttempt = func(context.Context, engine.OpenerOptions, store.NodeRec, time.Duration) core.QUICAttempt {
			return core.QUICAttempt{Class: "timeout"}
		}
	})
	hy2(t, e, "alpha")
	out := e.must(t, "quic", "test", "-modes", "off,on", "-repeats", "1")
	if !strings.Contains(out, "Ни один вариант не прошёл") {
		t.Fatal(out)
	}
	if code, _, errs := e.run("quic", "test", "-modes", "off,on", "-repeats", "1", "-apply"); code != 1 || !strings.Contains(errs, "применять нечего") {
		t.Fatalf("%d %s", code, errs)
	}
}
