package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

// Круг шифрования: расшифровка даёт то же, неверная фраза и подмена не проходят, параметры вне пределов отвергаются.
func TestBackupEncryptionRoundTrip(t *testing.T) {
	plain := []byte(`{"version":1,"secret":"hunter2"}`)
	enc, err := encryptBackup(plain, "фраза для копии")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(enc, []byte("hunter2")) {
		t.Fatal("открытый текст виден в конверте")
	}
	env, ok := isEncryptedBackup(enc)
	if !ok {
		t.Fatal("конверт не распознан")
	}
	got, err := decryptBackup(env, "фраза для копии")
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("расшифровка: %v %q", err, got)
	}
	if _, err := decryptBackup(env, "другая фраза"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("неверная фраза: %v", err)
	}
	if _, ok := isEncryptedBackup(plain); ok {
		t.Fatal("открытая копия принята за конверт")
	}
	// подмена шифртекста
	tampered := env
	ct := []byte(tampered.CT)
	if ct[10] == 'A' {
		ct[10] = 'B'
	} else {
		ct[10] = 'A'
	}
	tampered.CT = string(ct)
	if _, err := decryptBackup(tampered, "фраза для копии"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("подмена: %v", err)
	}
	// параметры из файла на сервере ограничены (память Argon2 не раздувается чужим файлом)
	evil := env
	evil.M = 8 * 1024 * 1024
	if _, err := decryptBackup(evil, "фраза для копии"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("m вне предела: %v", err)
	}
	evil = env
	evil.KDF = "md5"
	if _, err := decryptBackup(evil, "фраза для копии"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("неизвестный kdf: %v", err)
	}
	// два шифрования одного текста различаются (соль и nonce случайные)
	enc2, _ := encryptBackup(plain, "фраза для копии")
	if bytes.Equal(enc, enc2) {
		t.Fatal("шифрование детерминировано")
	}
}

// WebDAV с фразой: на сервере конверт без открытых данных; Fetch берёт сохранённую фразу, чужой фразой отказ, без фразы ErrNeedPassphrase.
func TestWebDAVEncryptedBackup(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	dav := &fakeDAV{}
	srv := httptest.NewTLSServer(dav)
	defer srv.Close()
	c.webdavHTTP = srv.Client()
	ctx := context.Background()
	pass := "s3cret"
	if err := c.SetWebDAV(strings.TrimPrefix(srv.URL, "https://")+"/dav", "me", &pass); err != nil {
		t.Fatal(err)
	}
	if c.WebDAV().HasPassphrase {
		t.Fatal("фраза не задавалась")
	}
	phrase := "длинная парольная фраза"
	if err := c.SetWebDAVPassphrase(&phrase); err != nil {
		t.Fatal(err)
	}
	if !c.WebDAV().HasPassphrase {
		t.Fatal("фраза не сохранилась")
	}
	if _, err := c.WebDAVUpload(ctx); err != nil {
		t.Fatal(err)
	}
	var env map[string]any
	if err := json.Unmarshal(dav.file, &env); err != nil || env["brod_enc"] == nil || env["version"] != nil {
		t.Fatalf("на сервере не конверт: %v %.80s", err, dav.file)
	}
	// своя сохранённая фраза
	b, err := c.WebDAVFetch(ctx, "")
	if err != nil || b.Version < 1 {
		t.Fatalf("fetch со своей фразой: %v %+v", err, b)
	}
	// копия, зашифрованная на другом устройстве: фраза передаётся в запросе
	if err := c.SetWebDAVPassphrase(emptyStr()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WebDAVFetch(ctx, ""); !errors.Is(err, ErrNeedPassphrase) {
		t.Fatalf("без фразы: %v", err)
	}
	if _, err := c.WebDAVFetch(ctx, "не та"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("не та фраза: %v", err)
	}
	if b, err := c.WebDAVFetch(ctx, phrase); err != nil || b.Version < 1 {
		t.Fatalf("фраза в запросе: %v", err)
	}
	// выключенное шифрование: снова открытый JSON, читается без фразы
	if _, err := c.WebDAVUpload(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WebDAVFetch(ctx, ""); err != nil {
		t.Fatalf("открытая копия: %v", err)
	}
	// стирание настроек стирает и фразу
	if err := c.SetWebDAVPassphrase(&phrase); err != nil {
		t.Fatal(err)
	}
	if err := c.SetWebDAV("", "", nil); err != nil || c.WebDAV().HasPassphrase {
		t.Fatalf("фраза пережила стирание: %v", err)
	}
	// фраза не попадает ни в общий список настроек, ни в копию
	if err := c.SetWebDAVPassphrase(&phrase); err != nil {
		t.Fatal(err)
	}
	s, _ := c.Settings()
	for k, v := range s {
		if strings.Contains(k, "webdav") || strings.Contains(v, phrase) {
			t.Fatalf("фраза в настройках: %s=%s", k, v)
		}
	}
	bk, _ := json.Marshal(mustBackup(t, c))
	if bytes.Contains(bk, []byte(phrase)) {
		t.Fatal("фраза в копии")
	}
}

func mustBackup(t *testing.T, c *Core) Backup {
	t.Helper()
	b, err := c.ExportBackup()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func emptyStr() *string { s := ""; return &s }
