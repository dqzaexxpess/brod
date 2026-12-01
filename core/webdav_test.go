package core

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeDAV — минимальный WebDAV: одна папка /dav, один файл; Basic-аутентификация.
type fakeDAV struct {
	mu       sync.Mutex
	dirReady bool
	file     []byte
	methods  []string
	seenAuth string
}

func (d *fakeDAV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.methods = append(d.methods, r.Method+" "+r.URL.Path)
	u, p, ok := r.BasicAuth()
	d.seenAuth = u + ":" + p
	if !ok || u != "me" || p != "s3cret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case r.Method == "MKCOL" && r.URL.Path == "/dav":
		d.dirReady = true
		w.WriteHeader(http.StatusCreated)
	case r.URL.Path != "/dav/brod-backup.json":
		w.WriteHeader(http.StatusNotFound)
	case r.Method == http.MethodPut:
		if !d.dirReady {
			w.WriteHeader(http.StatusConflict)
			return
		}
		d.file, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodGet:
		if d.file == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(d.file)
	case r.Method == "PROPFIND":
		if d.file == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, `<?xml version="1.0"?><D:multistatus xmlns:D="DAV:"><D:response><D:href>/dav/brod-backup.json</D:href><D:propstat><D:prop>
<D:getcontentlength>`+strconv.Itoa(len(d.file))+`</D:getcontentlength><D:getlastmodified>Mon, 30 Nov 2026 10:00:00 GMT</D:getlastmodified></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response></D:multistatus>`)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func TestNormalizeWebDAVURL(t *testing.T) {
	for in, want := range map[string]string{
		"dav.example.org/remote.php/dav/files/me/": "https://dav.example.org/remote.php/dav/files/me",
		"https://h.example/x":                      "https://h.example/x",
		"http://192.168.1.5:5005/dav/?a=1#f":       "http://192.168.1.5:5005/dav",
		"":                                         "",
	} {
		if got, err := normalizeWebDAVURL(in); err != nil || got != want {
			t.Errorf("%q: %q %v, ждали %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"ftp://h/x", "https://u:p@h/x", "https://"} {
		if _, err := normalizeWebDAVURL(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: ждали ErrInvalid, получили %v", bad, err)
		}
	}
}

func TestWebDAVRoundTrip(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	dav := &fakeDAV{}
	srv := httptest.NewTLSServer(dav)
	defer srv.Close()
	c.webdavHTTP = srv.Client()
	ctx := context.Background()

	if _, err := c.WebDAVStat(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("без адреса: %v", err)
	}
	// адрес без схемы: берётся https (тестовый сервер только TLS)
	pass := "s3cret"
	if err := c.SetWebDAV(strings.TrimPrefix(srv.URL, "https://")+"/dav/", "me", &pass); err != nil {
		t.Fatal(err)
	}
	cfg := c.WebDAV()
	if cfg.URL != srv.URL+"/dav" || cfg.User != "me" || !cfg.HasPass || cfg.Insecure {
		t.Fatalf("настройки: %+v", cfg)
	}
	if rem, err := c.WebDAVStat(ctx); err != nil || rem.Exists {
		t.Fatalf("копии нет: %+v %v", rem, err)
	}
	if _, err := c.WebDAVFetch(ctx, ""); !errors.Is(err, ErrNoWebDAVBackup) {
		t.Fatalf("скачивание без копии: %v", err)
	}
	// первая отправка: папки нет, PUT даёт 409, создаётся MKCOL и PUT повторяется
	if _, err := c.WebDAVUpload(ctx); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(dav.methods, ","); !strings.Contains(got, "PUT /dav/brod-backup.json,MKCOL /dav,PUT /dav/brod-backup.json") {
		t.Fatalf("последовательность запросов: %s", got)
	}
	rem, err := c.WebDAVStat(ctx)
	if err != nil || !rem.Exists || rem.Size != int64(len(dav.file)) || rem.Modified.Year() != 2026 {
		t.Fatalf("после отправки: %+v %v", rem, err)
	}
	b, err := c.WebDAVFetch(ctx, "")
	if err != nil || b.Version != BackupVersion {
		t.Fatalf("скачивание: %+v %v", b, err)
	}
	// пароль в копию не попадает ни в каком виде
	if strings.Contains(string(dav.file), "s3cret") || strings.Contains(string(dav.file), "webdav") {
		t.Fatal("настройки WebDAV попали в копию")
	}
	if all, _ := c.Settings(); func() bool {
		for k, v := range all {
			if strings.Contains(k, "webdav") || strings.Contains(v, "s3cret") {
				return true
			}
		}
		return false
	}() {
		t.Fatal("настройки WebDAV в общем списке")
	}
	// не копия
	dav.mu.Lock()
	dav.file = []byte(`{"hello":"world"}`)
	dav.mu.Unlock()
	if _, err := c.WebDAVFetch(ctx, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("чужой файл: %v", err)
	}
	// неверный пароль: понятная ошибка без пароля в тексте
	bad := "wrong-pass-123"
	if err := c.SetWebDAV(srv.URL+"/dav", "me", &bad); err != nil {
		t.Fatal(err)
	}
	_, err = c.WebDAVUpload(ctx)
	if !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), bad) {
		t.Fatalf("неверный пароль: %v", err)
	}
	// пароль не передан — прежний остаётся; пустой адрес стирает всё
	if err := c.SetWebDAV(srv.URL+"/dav", "me", nil); err != nil || !c.WebDAV().HasPass {
		t.Fatal("пароль потерян при сохранении без пароля")
	}
	if err := c.SetWebDAV("", "", nil); err != nil {
		t.Fatal(err)
	}
	if cfg := c.WebDAV(); cfg.URL != "" || cfg.User != "" || cfg.HasPass {
		t.Fatalf("после стирания: %+v", cfg)
	}
}

func TestWebDAVHTTPWarningAndPlain(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	dav := &fakeDAV{dirReady: true}
	srv := httptest.NewServer(dav)
	defer srv.Close()
	pass := "s3cret"
	if err := c.SetWebDAV(srv.URL+"/dav", "me", &pass); err != nil {
		t.Fatal(err)
	}
	if !c.WebDAV().Insecure {
		t.Fatal("http не помечен как небезопасный")
	}
	if _, err := c.WebDAVUpload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if dav.seenAuth != "me:s3cret" {
		t.Fatalf("учётные данные не дошли: %q", dav.seenAuth)
	}
}
