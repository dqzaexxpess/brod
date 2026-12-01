package core

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"runtime"
	"strings"

	"brod/aggregator"
	"brod/store"
)

// Как загружается источник: свой User-Agent и (по желанию) HWID устройства. Такие панели подписок, как Remnawave, Marzban и Happ,
// различают устройства по заголовку x-hwid и сведениям x-device-os, x-ver-os, x-device-model; без них часть подписок отдаёт пустой
// ответ или упирается в лимит устройств. По умолчанию ничего этого не отправляется (как раньше): сервер подписки видит обычный запрос.

// settingHWIDSalt — случайная соль установки (в настройках, но вне белого списка: через API и копию не отдаётся и в отчёты не попадает).
// HWID = хэш соли: стабилен для установки, не раскрывает ни имя машины, ни её железо, а у копии, перенесённой на другое устройство, свой.
const settingHWIDSalt = "sources.hwid_salt"

const maxUserAgentLen = 256

// ValidUserAgent проверяет User-Agent источника: пусто (по умолчанию), печатные символы, до 256 байт.
func ValidUserAgent(ua string) error {
	if len(ua) > maxUserAgentLen {
		return fmt.Errorf("слишком длинный User-Agent (больше %d байт)", maxUserAgentLen)
	}
	for _, r := range ua {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("в User-Agent недопустимы управляющие символы")
		}
	}
	return nil
}

// hwid возвращает идентификатор устройства для заголовка x-hwid (32 символа hex); соль создаётся при первом обращении.
func (c *Core) hwid() string {
	salt, _, _ := c.st.Setting(settingHWIDSalt)
	if salt == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return ""
		}
		salt = hex.EncodeToString(b)
		if err := c.st.SetSetting(settingHWIDSalt, salt); err != nil {
			return "" // без сохранённой соли идентификатор менялся бы при каждой загрузке
		}
	}
	sum := sha256.Sum256([]byte("brod-hwid:" + salt))
	return hex.EncodeToString(sum[:16])
}

// deviceOS — название системы в принятом у панелей написании.
func deviceOS() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	case "android":
		return "Android"
	case "darwin":
		return "macOS"
	case "ios":
		return "iOS"
	}
	return runtime.GOOS
}

// hwidHeaders — заголовки устройства (пустые значения опускаются).
func (c *Core) hwidHeaders() map[string]string {
	h := map[string]string{
		"x-hwid":         c.hwid(),
		"x-device-os":    deviceOS(),
		"x-ver-os":       osVersion(),
		"x-device-model": "Brod " + runtime.GOOS + "/" + runtime.GOARCH,
	}
	for k, v := range h {
		if v = strings.TrimSpace(v); v == "" {
			delete(h, k)
		} else {
			h[k] = v
		}
	}
	return h
}

// applyFetchOpts переносит настройки загрузки записи источника в aggregator.Source.
func (c *Core) applyFetchOpts(s *aggregator.Source, r store.SourceRec) {
	s.UserAgent = r.UserAgent
	if r.HWID {
		if h := c.hwidHeaders(); h["x-hwid"] != "" {
			s.Headers = h
		}
	}
}

// SetSourceOptions задаёт источнику свой User-Agent (пусто = стандартный) и отправку HWID. Значения в журнал не пишутся.
// Кэш ETag источника сбрасывается: сервер мог отдать другой ответ для другого клиента, а «не изменилось» вернуло бы старый.
func (c *Core) SetSourceOptions(name, userAgent string, hwid bool, initiator string) error {
	userAgent = strings.TrimSpace(userAgent)
	if err := ValidUserAgent(userAgent); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := c.st.SetSourceFetchOpts(name, userAgent, hwid); err != nil {
		return err
	}
	if c.cfg.CacheDir != "" {
		_ = os.Remove(aggregator.CacheBase(c.cfg.CacheDir, name) + ".etag")
	}
	what := "User-Agent по умолчанию"
	if userAgent != "" {
		what = "свой User-Agent"
	}
	if hwid {
		what += ", HWID отправляется"
	} else {
		what += ", HWID не отправляется"
	}
	c.bus.Publish(store.Event{Kind: EvSource, Initiator: initiator, Detail: name + ": " + what})
	return nil
}
