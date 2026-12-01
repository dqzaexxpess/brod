package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"brod/aggregator"
)

func hdrCore(t *testing.T, url string) *Core {
	t.Helper()
	c, err := New(Config{StateDir: t.TempDir(), AppPort: nextPort(), LogLevel: "error", Manual: true, SeedSources: []aggregator.Source{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err := c.AddSource("S", url, "", 1, "user"); err != nil {
		t.Fatal(err)
	}
	return c
}

// Умолчание не меняет запрос: ни своего User-Agent, ни HWID. Свой User-Agent и HWID задаются источнику, HWID стабилен для установки,
// значения не попадают ни в события, ни в итог, а ETag сбрасывается при смене настроек.
func TestSourceUserAgentAndHWID(t *testing.T) {
	var mu sync.Mutex
	var last http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		last = r.Header.Clone()
		mu.Unlock()
		if r.Header.Get("If-None-Match") == `"e"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"e"`)
		fmt.Fprintln(w, vlessLink(1))
	}))
	defer srv.Close()
	c := hdrCore(t, srv.URL)
	get := func() http.Header {
		if _, err := c.Refresh(context.Background(), "user"); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		return last
	}
	h := get()
	if h.Get("X-Hwid") != "" || strings.HasPrefix(h.Get("User-Agent"), "Happ") {
		t.Fatalf("по умолчанию лишние заголовки: %v", h)
	}
	if err := c.SetSourceOptions("S", " Happ/2.0 ", true, "user"); err != nil {
		t.Fatal(err)
	}
	if h = get(); h.Get("If-None-Match") != "" {
		t.Errorf("после смены настроек ETag должен сбрасываться: %v", h)
	}
	id := h.Get("X-Hwid")
	if h.Get("User-Agent") != "Happ/2.0" || len(id) != 32 || h.Get("X-Device-Os") == "" || h.Get("X-Device-Model") == "" {
		t.Fatalf("заголовки: %v", h)
	}
	if h = get(); h.Get("X-Hwid") != id {
		t.Errorf("HWID не стабилен: %q и %q", id, h.Get("X-Hwid"))
	}
	// повторная запись источника (старт, повторное добавление) настроек не сбрасывает
	if err := c.AddSource("S", srv.URL, "", 1, "user"); err != nil {
		t.Fatal(err)
	}
	if h = get(); h.Get("X-Hwid") != id || h.Get("User-Agent") != "Happ/2.0" {
		t.Errorf("настройки потеряны: %v", h)
	}
	// значения не светятся: журнал событий, список источников, копия без самого HWID
	evs, _ := c.st.LastEvents(200)
	for _, e := range evs {
		if strings.Contains(e.Detail, id) || strings.Contains(e.Detail, "Happ/2.0") {
			t.Errorf("значение в событии: %q", e.Detail)
		}
	}
	list, _ := c.Sources()
	if !list[0].HWID || list[0].UserAgent != "Happ/2.0" {
		t.Errorf("представление: %+v", list[0])
	}
	b, err := c.ExportBackup()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(b)
	if strings.Contains(string(raw), id) {
		t.Error("HWID попал в копию")
	}
	if s, _ := c.Settings(); func() bool { _, ok := s[settingHWIDSalt]; return ok }() {
		t.Error("соль в списке настроек")
	}
	// выключение возвращает прежнее поведение
	if err := c.SetSourceOptions("S", "", false, "user"); err != nil {
		t.Fatal(err)
	}
	if h = get(); h.Get("X-Hwid") != "" || h.Get("User-Agent") == "Happ/2.0" {
		t.Errorf("после выключения: %v", h)
	}
}

func TestSourceOptionsValidation(t *testing.T) {
	c := hdrCore(t, "https://example.org/s")
	for _, ua := range []string{"a\r\nX-Evil: 1", strings.Repeat("a", 300), "a\x00b"} {
		if err := c.SetSourceOptions("S", ua, false, "user"); err == nil {
			t.Errorf("User-Agent %q принят", ua)
		}
	}
	if err := c.SetSourceOptions("нет-такого", "x", false, "user"); err == nil {
		t.Error("несуществующий источник")
	}
}

// Копия: поля переносятся, а старая копия без полей восстанавливается как раньше.
func TestBackupKeepsSourceOptions(t *testing.T) {
	c := hdrCore(t, "https://example.org/s")
	if err := c.SetSourceOptions("S", "UA/1", true, "user"); err != nil {
		t.Fatal(err)
	}
	b, err := c.ExportBackup()
	if err != nil || len(b.Sources) != 1 || b.Sources[0].UserAgent != "UA/1" || !b.Sources[0].HWID {
		t.Fatalf("%+v %v", b.Sources, err)
	}
	c2 := hdrCore(t, "https://example.org/other")
	_ = c2.RemoveSource("S", "user")
	if _, err := c2.ImportBackup(b, "user"); err != nil {
		t.Fatal(err)
	}
	recs, _ := c2.st.Sources()
	if len(recs) != 1 || recs[0].UserAgent != "UA/1" || !recs[0].HWID {
		t.Fatalf("после восстановления: %+v", recs)
	}
	// старая копия: JSON без новых полей
	var old Backup
	if err := json.Unmarshal([]byte(`{"version":1,"sources":[{"name":"O","url":"https://example.org/o","priority":3,"enabled":true}]}`), &old); err != nil {
		t.Fatal(err)
	}
	c3 := hdrCore(t, "https://example.org/x")
	if rep, err := c3.ImportBackup(old, "user"); err != nil || rep.Sources != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	recs, _ = c3.st.Sources()
	for _, r := range recs {
		if r.ID == "O" && (r.UserAgent != "" || r.HWID) {
			t.Errorf("старая копия: %+v", r)
		}
	}
}
