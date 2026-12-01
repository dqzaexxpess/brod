package core

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"brod/ota"
)

// tvRig — ядро с заданным ключом платформы и манифест с двумя файлами (телефон и ТВ) разного содержимого.
func tvRig(t *testing.T, platform string) (*Core, ed25519.PublicKey, func(pubVer int, app string, platforms ...string) ([]byte, []byte)) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c := cfgCore(t, func(cfg *Config) {
		cfg.AppVersion, cfg.UpdatePlatform, cfg.ReleasesKey = "0.3.0-android", platform, pub
	})
	mk := func(pubVer int, app string, platforms ...string) ([]byte, []byte) {
		assets := map[string]ota.Asset{}
		for _, p := range platforms {
			sum := sha256.Sum256([]byte(p))
			assets[p] = ota.Asset{URL: "https://example.org/" + p + ".apk", SHA256: hex.EncodeToString(sum[:]), Size: 10}
		}
		doc, _ := json.Marshal(ota.ReleasesDoc{Version: pubVer, Release: ota.Release{App: app, Assets: assets}})
		return doc, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, doc)))
	}
	return c, pub, mk
}

func TestUpdateAssetChoicePhoneVsTV(t *testing.T) {
	both := []string{"android-arm64", "android-tv-arm64"}
	// телефон берёт только свой ключ, ТВ-файл не подхватывает
	c, pub, mk := tvRig(t, "android-arm64")
	doc, sig := mk(1, "0.4.0", both...)
	u, err := c.applyUpdateManifest(doc, sig, []ed25519.PublicKey{pub}, "test")
	if err != nil || !u.Available || u.URL != "https://example.org/android-arm64.apk" {
		t.Fatalf("телефон: %v %+v", err, u)
	}
	doc, sig = mk(2, "0.5.0", "android-tv-arm64")
	if u, err = c.applyUpdateManifest(doc, sig, []ed25519.PublicKey{pub}, "test"); err != nil || u.Available {
		t.Fatalf("телефон при документе только с ТВ-файлом не должен предлагать обновление: %v %+v", err, u)
	}
	// ТВ берёт только android-tv-*
	c, pub, mk = tvRig(t, "android-tv-arm64")
	doc, sig = mk(1, "0.4.0", both...)
	if u, err = c.applyUpdateManifest(doc, sig, []ed25519.PublicKey{pub}, "test"); err != nil || !u.Available || u.URL != "https://example.org/android-tv-arm64.apk" || u.Platform != "android-tv-arm64" {
		t.Fatalf("ТВ: %v %+v", err, u)
	}
	// без запасного перехода на телефонный файл
	doc, sig = mk(2, "0.5.0", "android-arm64")
	if u, err = c.applyUpdateManifest(doc, sig, []ed25519.PublicKey{pub}, "test"); err != nil || u.Available {
		t.Fatalf("ТВ без своего файла не должен брать телефонный: %v %+v", err, u)
	}
}

// ТВ-сборка ходит за releases-tv.json, телефон — за releases.json; счётчик публикаций у ТВ свой.
func TestTVBuildOwnManifestURLsAndCounter(t *testing.T) {
	c, pub, mk := tvRig(t, "android-tv-arm64")
	if !c.tvBuild() {
		t.Fatal("tvBuild должен быть истиной")
	}
	if got := c.updateURLs(); fmt.Sprint(got) != fmt.Sprint(defaultUpdateTVURLs) {
		t.Fatalf("адреса ТВ: %v", got)
	}
	for _, u := range defaultUpdateTVURLs {
		if !strings.HasSuffix(u, "/"+ota.ReleasesTVFile) {
			t.Errorf("адрес %s не ведёт на %s", u, ota.ReleasesTVFile)
		}
	}
	for _, u := range defaultUpdateURLs {
		if !strings.HasSuffix(u, "/"+ota.ReleasesFile) {
			t.Errorf("адрес телефона %s не ведёт на %s", u, ota.ReleasesFile)
		}
	}
	phone, _, _ := tvRig(t, "android-arm64")
	if phone.tvBuild() || fmt.Sprint(phone.updateURLs()) != fmt.Sprint(defaultUpdateURLs) {
		t.Fatal("телефон ходит не за releases.json")
	}
	doc, sig := mk(7, "0.4.0", "android-tv-arm64")
	if _, err := c.applyUpdateManifest(doc, sig, []ed25519.PublicKey{pub}, "test"); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := c.st.Setting(settingReleasesVersion + ".tv"); v != "7" {
		t.Fatalf("счётчик ТВ = %q, ожидалось 7", v)
	}
	if v, ok, _ := c.st.Setting(settingReleasesVersion); ok {
		t.Fatalf("общий счётчик телефона тронут: %q", v)
	}
}
