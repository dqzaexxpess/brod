package core

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Резервная копия в WebDAV. Клиент живёт в демоне, а не в приложении: копию собирает и применяет демон (ExportBackup/ImportBackup), а Android и
// настольное приложение ходят к нему одним API; Dart-клиент пришлось бы дублировать и на Android (отдельный путь через AndroidCore).
//
// Адрес, логин и пароль лежат в базе демона под ключами webdav.* (как токены и пароли серверов), но НЕ входят в settingRules: в общем списке
// настроек, в копии и в отчёте их нет, а пароль API не отдаёт никогда (только признак, что он задан). Копия содержит секреты серверов:
// по http она уходит открытым текстом, поэтому по умолчанию адрес берётся как https, а http допускается, но помечается предупреждением.
//
// Восстановление в два шага, как у файловой копии: демон только скачивает и проверяет копию (WebDAVFetch), приложение показывает «Копия
// изменит» (confirmRestore) и лишь после подтверждения отправляет её в POST /v1/backup.

const (
	setWebDAVURL  = "webdav.url"
	setWebDAVUser = "webdav.user"
	setWebDAVPass = "webdav.pass"

	// WebDAVFileName — имя файла копии в указанной папке (одна копия, перезаписывается).
	WebDAVFileName = "brod-backup.json"

	webdavMaxBody = 16 << 20
)

// WebDAVConfig — настройки WebDAV без пароля.
type WebDAVConfig struct {
	URL           string
	User          string
	HasPass       bool
	HasPassphrase bool // копия шифруется парольной фразой перед отправкой (webdavcrypt.go)
	Insecure      bool // адрес http: копия с секретами идёт открытым текстом
}

// WebDAVRemote — что лежит на сервере.
type WebDAVRemote struct {
	Exists   bool
	Size     int64
	Modified time.Time
}

// normalizeWebDAVURL приводит адрес к виду https://хост/путь без хвостового «/»; без схемы подставляется https.
func normalizeWebDAVURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%w: неверный адрес WebDAV", ErrInvalid)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", fmt.Errorf("%w: адрес WebDAV: только https или http", ErrInvalid)
	}
	if u.User != nil {
		return "", fmt.Errorf("%w: логин и пароль вводятся в своих полях, не в адресе", ErrInvalid)
	}
	u.RawQuery, u.Fragment = "", ""
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), nil
}

// WebDAV возвращает текущие настройки (без пароля).
func (c *Core) WebDAV() WebDAVConfig {
	u, _, _ := c.st.Setting(setWebDAVURL)
	user, _, _ := c.st.Setting(setWebDAVUser)
	pass, _, _ := c.st.Setting(setWebDAVPass)
	phrase, _, _ := c.st.Setting(setWebDAVPassphrase)
	return WebDAVConfig{URL: u, User: user, HasPass: pass != "", HasPassphrase: phrase != "", Insecure: strings.HasPrefix(u, "http://") && phrase == ""}
}

// SetWebDAVPassphrase задаёт парольную фразу шифрования копии: nil — оставить прежнюю, пустая — выключить шифрование.
func (c *Core) SetWebDAVPassphrase(phrase *string) error {
	if phrase == nil {
		return nil
	}
	if len(*phrase) > 1024 {
		return fmt.Errorf("%w: слишком длинная парольная фраза", ErrInvalid)
	}
	if *phrase == "" {
		return c.st.DeleteSetting(setWebDAVPassphrase)
	}
	return c.st.SetSetting(setWebDAVPassphrase, *phrase)
}

// SetWebDAV сохраняет настройки. pass == nil — оставить прежний пароль; пустой адрес стирает все три значения.
func (c *Core) SetWebDAV(rawURL, user string, pass *string) error {
	u, err := normalizeWebDAVURL(rawURL)
	if err != nil {
		return err
	}
	if len(user) > 256 || (pass != nil && len(*pass) > 1024) {
		return fmt.Errorf("%w: слишком длинный логин или пароль", ErrInvalid)
	}
	if u == "" {
		for _, k := range []string{setWebDAVURL, setWebDAVUser, setWebDAVPass, setWebDAVPassphrase} {
			if err := c.st.DeleteSetting(k); err != nil {
				return err
			}
		}
		return nil
	}
	if err := c.st.SetSetting(setWebDAVURL, u); err != nil {
		return err
	}
	if err := c.st.SetSetting(setWebDAVUser, strings.TrimSpace(user)); err != nil {
		return err
	}
	if pass != nil {
		if *pass == "" {
			return c.st.DeleteSetting(setWebDAVPass)
		}
		return c.st.SetSetting(setWebDAVPass, *pass)
	}
	return nil
}

func (c *Core) webdavDo(ctx context.Context, method, target string, body []byte, hdr map[string]string) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd)
	if err != nil {
		return nil, err
	}
	user, _, _ := c.st.Setting(setWebDAVUser)
	pass, _, _ := c.st.Setting(setWebDAVPass)
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	hc := c.webdavHTTP
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		// url.Error содержит адрес без секретов (пароль идёт заголовком); тело и заголовки в сообщение не попадают
		return nil, fmt.Errorf("WebDAV недоступен: %w", err)
	}
	return resp, nil
}

func (c *Core) webdavBase() (string, error) {
	u, _, _ := c.st.Setting(setWebDAVURL)
	if u == "" {
		return "", fmt.Errorf("%w: адрес WebDAV не задан", ErrInvalid)
	}
	return u, nil
}

// webdavStatus переводит неуспешный ответ сервера в понятную ошибку.
func webdavStatus(resp *http.Response, what string) error {
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return fmt.Errorf("%w: WebDAV: неверный логин или пароль (%s)", ErrInvalid, what)
	case http.StatusForbidden:
		return fmt.Errorf("%w: WebDAV: доступ запрещён (%s)", ErrInvalid, what)
	}
	return fmt.Errorf("WebDAV: %s: сервер ответил %d %s", what, resp.StatusCode, http.StatusText(resp.StatusCode))
}

type davMultistatus struct {
	Responses []struct {
		Props []struct {
			Length   string `xml:"getcontentlength"`
			Modified string `xml:"getlastmodified"`
		} `xml:"propstat>prop"`
	} `xml:"response"`
}

// WebDAVStat проверяет доступ (PROPFIND) и сообщает, есть ли на сервере копия. Нет копии — не ошибка.
func (c *Core) WebDAVStat(ctx context.Context) (WebDAVRemote, error) {
	var r WebDAVRemote
	base, err := c.webdavBase()
	if err != nil {
		return r, err
	}
	resp, err := c.webdavDo(ctx, "PROPFIND", base+"/"+WebDAVFileName, []byte(`<?xml version="1.0"?><propfind xmlns="DAV:"><prop><getcontentlength/><getlastmodified/></prop></propfind>`),
		map[string]string{"Depth": "0", "Content-Type": "application/xml"})
	if err != nil {
		return r, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return r, nil
	case resp.StatusCode != http.StatusMultiStatus && resp.StatusCode != http.StatusOK:
		return r, webdavStatus(resp, "проверка")
	}
	var ms davMultistatus
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&ms); err != nil {
		return r, fmt.Errorf("WebDAV: непонятный ответ сервера: %w", err)
	}
	r.Exists = true
	for _, rs := range ms.Responses {
		for _, p := range rs.Props {
			fmt.Sscan(strings.TrimSpace(p.Length), &r.Size)
			if t, err := http.ParseTime(strings.TrimSpace(p.Modified)); err == nil {
				r.Modified = t
			}
		}
	}
	return r, nil
}

// WebDAVUpload собирает копию и кладёт её на сервер (PUT). Если папки нет, создаёт её (MKCOL) и повторяет.
func (c *Core) WebDAVUpload(ctx context.Context) (WebDAVRemote, error) {
	base, err := c.webdavBase()
	if err != nil {
		return WebDAVRemote{}, err
	}
	b, err := c.ExportBackup()
	if err != nil {
		return WebDAVRemote{}, err
	}
	data, err := json.Marshal(b)
	if err != nil {
		return WebDAVRemote{}, err
	}
	if phrase, _, _ := c.st.Setting(setWebDAVPassphrase); phrase != "" {
		if data, err = encryptBackup(data, phrase); err != nil {
			return WebDAVRemote{}, err
		}
	}
	put := func() (*http.Response, error) {
		return c.webdavDo(ctx, http.MethodPut, base+"/"+WebDAVFileName, data, map[string]string{"Content-Type": "application/json"})
	}
	resp, err := put()
	if err != nil {
		return WebDAVRemote{}, err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusConflict { // нет промежуточной папки
		if mk, err := c.webdavDo(ctx, "MKCOL", base, nil, nil); err == nil {
			mk.Body.Close()
			if resp, err = put(); err != nil {
				return WebDAVRemote{}, err
			}
			resp.Body.Close()
		}
	}
	if resp.StatusCode/100 != 2 {
		return WebDAVRemote{}, webdavStatus(resp, "отправка")
	}
	return WebDAVRemote{Exists: true, Size: int64(len(data)), Modified: time.Now()}, nil
}

// WebDAVFetch скачивает копию (GET) и проверяет формат. Применяет её не демон: приложение сначала показывает, что копия изменит.
func (c *Core) WebDAVFetch(ctx context.Context, passphrase string) (Backup, error) {
	var b Backup
	base, err := c.webdavBase()
	if err != nil {
		return b, err
	}
	resp, err := c.webdavDo(ctx, http.MethodGet, base+"/"+WebDAVFileName, nil, nil)
	if err != nil {
		return b, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return b, fmt.Errorf("%w: на сервере нет файла %s", ErrNoWebDAVBackup, WebDAVFileName)
	}
	if resp.StatusCode != http.StatusOK {
		return b, webdavStatus(resp, "скачивание")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, webdavMaxBody+1))
	if err != nil {
		return b, fmt.Errorf("WebDAV: чтение ответа: %w", err)
	}
	if len(body) > webdavMaxBody {
		return b, fmt.Errorf("%w: файл копии слишком большой", ErrInvalid)
	}
	if env, enc := isEncryptedBackup(body); enc {
		if passphrase == "" {
			passphrase, _, _ = c.st.Setting(setWebDAVPassphrase)
		}
		if passphrase == "" {
			return b, ErrNeedPassphrase
		}
		if body, err = decryptBackup(env, passphrase); err != nil {
			return b, err
		}
	}
	if err := json.Unmarshal(body, &b); err != nil || b.Version < 1 {
		return Backup{}, fmt.Errorf("%w: файл на сервере не похож на копию Brod", ErrInvalid)
	}
	if b.Version > BackupVersion {
		return Backup{}, fmt.Errorf("%w: копия сделана более новой версией (формат %d, поддерживается %d)", ErrInvalid, b.Version, BackupVersion)
	}
	return b, nil
}

// ErrNoWebDAVBackup — на сервере нет файла копии.
var ErrNoWebDAVBackup = errors.New("копии нет")
