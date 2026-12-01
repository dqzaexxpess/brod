package translator

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// Ключи в тестах заведомо фиктивные (байты 0..31 и 32..63 в base64); публичный ключ пира — общеизвестный ключ Cloudflare WARP.
const (
	fakePriv1 = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	fakePriv2 = "ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8="
	warpPub   = "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo="
)

const wgConf = `# профиль
[Interface]
Address = 172.16.0.2, 2606:4700:110:86fb:bdae:3e42:1356:8e8d
MTU = 1380
PrivateKey = ` + fakePriv1 + `
PostUp = rm -rf /
DNS = 1.1.1.1
Jc = 4
Jmin = 40
Jmax = 70
H1 = 1
H2 = 2
H3 = 3
H4 = 4
I1 = <b 0xce000000010897a297ec>

[Peer]
Endpoint = 8.34.146.9:878
PublicKey = ` + warpPub + `
PersistentKeepalive = 15
AllowedIPs = 10.0.0.0/8
`

// Файл из «Блокнота» Windows начинается с метки порядка байт: первый [Interface] не должен теряться.
func TestWGQuickLinksBOM(t *testing.T) {
	if got := WGQuickLinks("\ufeff" + wgConf); len(got) != 1 {
		t.Fatalf("с меткой порядка байт ссылок %d, нужна 1", len(got))
	}
}

func TestWGQuickLinksRoundTrip(t *testing.T) {
	links := WGQuickLinks(wgConf)
	if len(links) != 1 {
		t.Fatalf("ссылок %d", len(links))
	}
	if strings.Contains(links[0], "PostUp") || strings.Contains(links[0], "rm%20") || strings.Contains(links[0], "1.1.1.1") {
		t.Fatalf("лишние поля попали в ссылку: %s", links[0])
	}
	o, err := Parse(links[0])
	if err != nil {
		t.Fatal(err)
	}
	if !o.Endpoint || o.Proto != "wireguard" {
		t.Fatalf("ожидался endpoint wireguard: %+v", o)
	}
	opts := o.Opts
	peer := opts["peers"].([]any)[0].(map[string]any)
	if peer["address"] != "8.34.146.9" || peer["port"] != 878 || peer["public_key"] != warpPub {
		t.Fatalf("peer: %v", peer)
	}
	if peer["persistent_keepalive_interval"] != 15 {
		t.Fatalf("PersistentKeepalive из конфига потерян: %v", peer)
	}
	if opts["private_key"] != fakePriv1 || opts["mtu"] != 1380 {
		t.Fatalf("interface: %v", opts)
	}
	if opts["jc"] != uint64(4) || opts["jmin"] != uint64(40) || opts["jmax"] != uint64(70) || opts["h4"] != uint64(4) {
		t.Fatalf("параметры AmneziaWG: %v", opts)
	}
	if opts["i1"] != "<b 0xce000000010897a297ec>" {
		t.Fatalf("i1 потерян или искажён: %v", opts["i1"])
	}
}

func TestWGQuickLinksMultipleAndInvalid(t *testing.T) {
	two := wgConf + "\n[Interface]\nAddress = 172.16.0.2\nPrivateKey = " + fakePriv2 + "\n[Peer]\nPublicKey = " + warpPub + "\nEndpoint = [2606:4700:d0::a29f:c001]:2408\n"
	links := WGQuickLinks(two)
	if len(links) != 2 {
		t.Fatalf("ожидалось 2 конфига, получено %d", len(links))
	}
	o, err := Parse(links[1])
	if err != nil || o.Opts["peers"].([]any)[0].(map[string]any)["address"] != "2606:4700:d0::a29f:c001" {
		t.Fatalf("IPv6 endpoint: %v %v", o, err)
	}
	for _, bad := range []string{"", "[Interface]\nPrivateKey = x\n", "[Peer]\nEndpoint = a:1\n", "обычный текст"} {
		if got := WGQuickLinks(bad); len(got) != 0 {
			t.Errorf("%q: неожиданные ссылки %v", bad, got)
		}
	}
}

// PersistentKeepalive вне диапазона 1–65535 и нечисловой в ссылку не попадает.
func TestWGQuickKeepaliveBounds(t *testing.T) {
	for _, bad := range []string{"0", "-5", "70000", "abc", ""} {
		conf := strings.Replace(wgConf, "PersistentKeepalive = 15", "PersistentKeepalive = "+bad, 1)
		links := WGQuickLinks(conf)
		if len(links) != 1 {
			t.Fatalf("%q: ссылок %d", bad, len(links))
		}
		if strings.Contains(links[0], "keepalive") {
			t.Errorf("%q: keepalive не должен попасть в ссылку: %s", bad, links[0])
		}
	}
}

// «Поделиться» WireGuard и AmneziaWG: Parse(ToLink(opts)) даёт те же параметры, что и исходный разбор (включая I1 и keepalive),
// а из JSON из базы (числа float64, списки []any) выходит та же ссылка.
func TestToLinkWireGuardRoundTrip(t *testing.T) {
	o1, err := Parse(WGQuickLinks(wgConf)[0])
	if err != nil {
		t.Fatal(err)
	}
	out, err := ToLink(o1.Opts, "друг")
	if err != nil {
		t.Fatalf("экспорт: %v", err)
	}
	if !strings.HasPrefix(out, "wireguard://") || !strings.HasSuffix(out, "#%D0%B4%D1%80%D1%83%D0%B3") {
		t.Fatalf("ссылка: %s", out)
	}
	o2, err := Parse(out)
	if err != nil {
		t.Fatalf("повторный разбор %q: %v", out, err)
	}
	if !reflect.DeepEqual(o1.Opts, o2.Opts) {
		t.Errorf("экспорт: %s\n  было:  %v\n  стало: %v", out, o1.Opts, o2.Opts)
	}
	// как приходит из базы: через JSON
	raw, _ := json.Marshal(o1.Opts)
	var fromDB map[string]any
	if err := json.Unmarshal(raw, &fromDB); err != nil {
		t.Fatal(err)
	}
	out2, err := ToLink(fromDB, "друг")
	if err != nil {
		t.Fatalf("экспорт из JSON: %v", err)
	}
	if out2 != out {
		t.Errorf("ссылка из JSON отличается:\n  %s\n  %s", out, out2)
	}
	// reserved, psk и IPv6-эндпоинт
	l := "wireguard://" + url.QueryEscape(fakePriv1) + "@[2001:db8::1]:51820?publickey=" + url.QueryEscape(warpPub) + "&presharedkey=" + url.QueryEscape(fakePriv2) + "&address=10.0.0.2%2F32&reserved=1,2,3&keepalive=25"
	p1, err := Parse(l)
	if err != nil {
		t.Fatal(err)
	}
	e2, err := ToLink(p1.Opts, "")
	if err != nil {
		t.Fatal(err)
	}
	if p2, err := Parse(e2); err != nil || !reflect.DeepEqual(p1.Opts, p2.Opts) {
		t.Errorf("reserved/psk/IPv6: %v\n  было:  %v\n  ссылка: %s", err, p1.Opts, e2)
	}
}

func TestToLinkWireGuardNoPeer(t *testing.T) {
	for name, opts := range map[string]map[string]any{
		"нет пиров":     {"type": "wireguard", "private_key": fakePriv1, "address": []string{"10.0.0.2/32"}},
		"нет адреса":    {"type": "wireguard", "private_key": fakePriv1, "address": []string{"10.0.0.2/32"}, "peers": []any{map[string]any{"public_key": warpPub}}},
		"нет ключа":     {"type": "wireguard", "address": []string{"10.0.0.2/32"}, "peers": []any{map[string]any{"address": "1.2.3.4", "port": 1, "public_key": warpPub}}},
		"нет адреса if": {"type": "wireguard", "private_key": fakePriv1, "peers": []any{map[string]any{"address": "1.2.3.4", "port": 1, "public_key": warpPub}}},
	} {
		if _, err := ToLink(opts, ""); err == nil {
			t.Errorf("%s: ожидалась ошибка", name)
		}
	}
}
