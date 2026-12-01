package warp

import (
	"encoding/hex"
	"strings"
	"testing"

	"brod/translator"
)

// Ключи в тестах фиктивные (байты 0..31 и 32..63 в base64); публичный ключ пира WARP общеизвестен.
func confAccount() *Account {
	return &Account{
		PrivateKey:    "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
		PeerPublicKey: "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo=",
		AddrV4:        "172.16.0.2", AddrV6: "2606:4700:110:8e60:5cb6:858d:8906:97cb",
	}
}

func decodeCPS(t *testing.T, s string) []byte {
	t.Helper()
	if !strings.HasPrefix(s, "<b 0x") || !strings.HasSuffix(s, ">") {
		t.Fatalf("не <b 0x…>: %q", s)
	}
	b, err := hex.DecodeString(s[len("<b 0x") : len(s)-1])
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWGQuickDNSMaskMatchesWorkingProfile(t *testing.T) {
	conf, err := confAccount().WGQuick(ConfOptions{Mask: "dns"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"MTU = 1280", "Jc = 4", "Jmin = 40", "Jmax = 70", "S1 = 0", "S2 = 0", "H1 = 1", "H2 = 2", "H3 = 3", "H4 = 4",
		"Endpoint = 162.159.192.1:4500", "PersistentKeepalive = 25", "AllowedIPs = 0.0.0.0/0, ::/0", "Address = 172.16.0.2/32, 2606:4700:110:8e60:5cb6:858d:8906:97cb/128"} {
		if !strings.Contains(conf, want) {
			t.Errorf("нет %q в профиле:\n%s", want, conf)
		}
	}
	var i1 string
	for _, l := range strings.Split(conf, "\n") {
		if strings.HasPrefix(l, "I1 = ") {
			i1 = strings.TrimPrefix(l, "I1 = ")
		}
	}
	pkt := decodeCPS(t, i1)
	// 2 байта идентификатора, затем 01 00 00 01 00 00 00 00 00 00 и имя yandex.ru, тип A, класс IN: как в рабочем профиле
	want := "010000010000000000000679616e6465780272750000010001"
	if got := hex.EncodeToString(pkt[2:]); got != want {
		t.Fatalf("DNS-запрос:\n  есть  %s\n  ждали %s", got, want)
	}
}

func TestWGQuickMasksAndDefaults(t *testing.T) {
	a := confAccount()
	none, err := a.WGQuick(ConfOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(none, "Jc =") || strings.Contains(none, "I1 =") || !strings.Contains(none, "Endpoint = engage.cloudflareclient.com:2408") {
		t.Errorf("обычный WireGuard:\n%s", none)
	}
	stun, err := a.WGQuick(ConfOptions{Mask: "stun", Endpoint: "188.114.96.74", Port: 500, IPv4Only: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stun, "Endpoint = 188.114.96.74:500") || strings.Contains(stun, "::/0") || strings.Contains(stun, "2606:4700:110") {
		t.Errorf("stun + IPv4Only:\n%s", stun)
	}
	for _, l := range strings.Split(stun, "\n") {
		if strings.HasPrefix(l, "I1 = ") {
			p := decodeCPS(t, strings.TrimPrefix(l, "I1 = "))
			if len(p) != 20 || p[0] != 0 || p[1] != 1 || hex.EncodeToString(p[4:8]) != "2112a442" {
				t.Errorf("STUN-пакет: %x", p)
			}
		}
	}
	custom, err := a.WGQuick(ConfOptions{Mask: "dns", MaskDomain: "ya.ru", MTU: 1380, Keepalive: 15, Jc: 3, Jmin: 30, Jmax: 80})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"MTU = 1380", "PersistentKeepalive = 15", "Jc = 3", "Jmin = 30", "Jmax = 80"} {
		if !strings.Contains(custom, w) {
			t.Errorf("нет %q", w)
		}
	}
	noV6 := &Account{PrivateKey: a.PrivateKey, PeerPublicKey: a.PeerPublicKey, AddrV4: a.AddrV4}
	if c, err := noV6.WGQuick(ConfOptions{Mask: "dns"}); err != nil || strings.Contains(c, "::/0") {
		t.Errorf("без IPv6-адреса: %v\n%s", err, c)
	}
}

func TestWGQuickRejectsBadInput(t *testing.T) {
	a := confAccount()
	for name, o := range map[string]ConfOptions{
		"quic браузер":       {Mask: "quic", Browser: "netscape"},
		"quic домен":         {Mask: "quic", MaskDomain: "a b"},
		"неизвестная":        {Mask: "x"},
		"домен с пробелом":   {Mask: "dns", MaskDomain: "ya ru"},
		"домен пустая метка": {Mask: "dns", MaskDomain: "a..b"},
		"длинная метка":      {Mask: "dns", MaskDomain: strings.Repeat("a", 64) + ".ru"},
		"MTU мал":            {MTU: 100},
		"MTU велик":          {MTU: 9000},
		"адрес с пробелом":   {Mask: "dns", Endpoint: "1.2.3.4 evil"},
		"адрес с переводом":  {Mask: "dns", Endpoint: "1.2.3.4\nPostUp = rm"},
	} {
		if _, err := a.WGQuick(o); err == nil {
			t.Errorf("%s: ожидалась ошибка", name)
		}
	}
	if _, err := (*Account)(nil).WGQuick(ConfOptions{}); err == nil {
		t.Error("без аккаунта ожидалась ошибка")
	}
}

// Профиль, выданный генератором, наш же импорт принимает: параметры AmneziaWG, I1, MTU и keepalive доходят до узла.
func TestWGQuickImportsBackIntoBrod(t *testing.T) {
	conf, err := confAccount().WGQuick(ConfOptions{Mask: "dns", Keepalive: 20})
	if err != nil {
		t.Fatal(err)
	}
	links := translator.WGQuickLinks(conf)
	if len(links) != 1 {
		t.Fatalf("ссылок %d:\n%s", len(links), conf)
	}
	o, err := translator.Parse(links[0])
	if err != nil {
		t.Fatalf("разбор: %v\n%s", err, links[0])
	}
	if !o.Endpoint || o.Opts["jc"] != uint64(4) || o.Opts["mtu"] != 1280 {
		t.Fatalf("параметры: %v", o.Opts)
	}
	if s, _ := o.Opts["i1"].(string); !strings.HasPrefix(s, "<b 0x") {
		t.Fatalf("i1 потерян: %v", o.Opts["i1"])
	}
	peer := o.Opts["peers"].([]any)[0].(map[string]any)
	if peer["address"] != "162.159.192.1" || peer["port"] != 4500 || peer["persistent_keepalive_interval"] != 20 {
		t.Fatalf("пир: %v", peer)
	}
}

// Маски quic и sip строит движок: в профиле I1 нужной формы, у quic по умолчанию Chrome и www.google.com; повторный вызов даёт другой пакет.
func TestWGQuickQUICAndSIPFromEngine(t *testing.T) {
	a := confAccount()
	i1 := func(conf string) string {
		for _, l := range strings.Split(conf, "\n") {
			if strings.HasPrefix(l, "I1 = ") {
				return strings.TrimPrefix(l, "I1 = ")
			}
		}
		return ""
	}
	q1, err := a.WGQuick(ConfOptions{Mask: "quic"})
	if err != nil {
		t.Fatal(err)
	}
	pkt := decodeCPS(t, i1(q1))
	if len(pkt) < 1200 {
		t.Errorf("QUIC Initial короче 1200 байт: %d", len(pkt))
	}
	if !strings.Contains(q1, "Endpoint = 162.159.192.1:4500") || !strings.Contains(q1, "H1 = 1") {
		t.Errorf("quic профиль:\n%s", q1)
	}
	q2, _ := a.WGQuick(ConfOptions{Mask: "quic", MaskDomain: "www.google.com", Browser: "firefox"})
	if i1(q1) == i1(q2) {
		t.Error("два вызова дали одинаковый I1: нет случайности ClientHello")
	}
	s, err := a.WGQuick(ConfOptions{Mask: "sip"})
	if err != nil {
		t.Fatal(err)
	}
	if got := i1(s); !strings.HasPrefix(got, "<b 0x") && !strings.HasPrefix(got, "<r ") {
		t.Errorf("sip I1: %.40s", got)
	}
}
