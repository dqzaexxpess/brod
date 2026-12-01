package warp

import (
	"encoding/json"
	"strings"
	"testing"

	"brod/translator"
)

const awgConfHead = "[Interface]\nPrivateKey = " + fakePriv + "\nAddress = 10.8.0.2/32\n"
const awgConfPeer = "\n[Peer]\nPublicKey = " + fakePeer + "\nEndpoint = 203.0.113.7:51820\n"

func TestParseConfAWGSpellings(t *testing.T) {
	for name, body := range map[string]string{
		"как в wg-quick":      "Jc = 4\nJmin = 40\nJmax = 70\nS1 = 15\nS2 = 18\nH1 = 1\nH2 = 2\nH3 = 3\nH4 = 4\nI1 = <b 0xdeadbeef>\n",
		"без пробелов":        "Jc=4\nJmin=40\nJmax=70\nS1=15\nS2=18\nH1=1\nH2=2\nH3=3\nH4=4\nI1=<b 0xdeadbeef>\n",
		"верхний и смешанный": "JC = 4\njmin = 40\nJMAX = 70\ns1 = 15\nS2=18\nh1 = 1\nH2 = 2\nh3=3\nH4 = 4\ni1 = <b 0xdeadbeef>\n",
		"лишние пробелы":      "  Jc   =   4  \r\n\tJmin\t=\t40\r\nJmax =70 \r\nS1= 15\r\nS2 =18\r\nH1 = 1 \r\nH2=  2\r\nH3 = 3\r\nH4 =4\r\nI1  =  <b 0xdeadbeef>  \r\n",
		"нули слева":          "Jc = 04\nJmin = 040\nJmax = 0070\nS1 = 015\nS2 = 018\nH1 = 001\nH2 = 2\nH3 = 3\nH4 = 4\nI1 = <b 0xdeadbeef>\n",
	} {
		a, err := ParseConf(awgConfHead + body + awgConfPeer)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := map[string]string{"jc": "4", "jmin": "40", "jmax": "70", "s1": "15", "s2": "18", "h1": "1", "h2": "2", "h3": "3", "h4": "4", "i1": "<b 0xdeadbeef>"}
		if len(a.AWG) != len(want) {
			t.Fatalf("%s: %v", name, a.AWG)
		}
		for k, v := range want {
			if a.AWG[k] != v {
				t.Errorf("%s: %s = %q, ожидалось %q", name, k, a.AWG[k], v)
			}
		}
		if !a.HasAWG() || a.AWGLine() != "Jc 4, Jmin 40, Jmax 70, S1 15, S2 18, H1 1, H2 2, H3 3, H4 4, I1" {
			t.Errorf("%s: строка %q", name, a.AWGLine())
		}
	}
}

func TestParseConfAWGFull(t *testing.T) {
	a, err := ParseConf(awgConfHead + "S3 = 20\nS4 = 10\nH1 = 100-200\nH2 = 300 - 400\nI1 = <b 0x01><r 16>\nI2 = <b 0x02>\nI3 = <b 0x03>\nI4 = x\nI5 = <t>\nJc = 0\n" + awgConfPeer)
	if err != nil {
		t.Fatal(err)
	}
	if a.AWG["h1"] != "100-200" || a.AWG["h2"] != "300-400" || a.AWG["s3"] != "20" || a.AWG["s4"] != "10" || a.AWG["i1"] != "<b 0x01><r 16>" || a.AWG["i5"] != "<t>" || a.AWG["jc"] != "0" {
		t.Fatalf("%v", a.AWG)
	}
	if a.EndpointHost != "203.0.113.7:51820" {
		t.Fatal(a.EndpointHost)
	}
}

func TestParseConfWithoutAWG(t *testing.T) {
	a, err := ParseConf(awgConfHead + "DNS = 1.1.1.1\nMTU = 1280\n" + awgConfPeer)
	if err != nil {
		t.Fatal(err)
	}
	if a.HasAWG() || a.AWG != nil || a.AWGLine() != "" {
		t.Fatalf("параметров AWG быть не должно: %v", a.AWG)
	}
	// AWG-поля из [Peer] и неизвестные ключи не принимаются за свои
	a, err = ParseConf(awgConfHead + "\n[Peer]\nPublicKey = " + fakePeer + "\nJc = 9\nEndpoint = 1.2.3.4:5\n")
	if err != nil || a.HasAWG() {
		t.Fatalf("Jc в [Peer] не параметр интерфейса: %v %v", a.AWG, err)
	}
	// пустое значение пропускается
	a, err = ParseConf(awgConfHead + "Jc =\nI1 =   \n" + awgConfPeer)
	if err != nil || a.HasAWG() {
		t.Fatalf("пустые значения: %v %v", a.AWG, err)
	}
}

func TestParseConfAWGInvalid(t *testing.T) {
	for _, body := range []string{"Jc = abc\n", "Jc = 100000\n", "Jmax = -1\n", "H1 = 5-3\n", "H1 = 1-2-3\n", "H2 = x\n", "S1 = 99999\n", "I1 = " + strings.Repeat("a", 5000) + "\n"} {
		if _, err := ParseConf(awgConfHead + body + awgConfPeer); err == nil {
			t.Errorf("%q: ожидалась ошибка", body[:6])
		} else if strings.Contains(err.Error(), fakePriv) {
			t.Error("ключ в тексте ошибки")
		}
	}
}

func TestAccountAWGJSONCompat(t *testing.T) {
	// старый файл без поля читается как раньше и не пишет «awg» обратно
	var old Account
	if err := json.Unmarshal([]byte(`{"id":"x","private_key":"`+fakePriv+`","peer_public_key":"`+fakePeer+`","addr_v4":"172.16.0.2"}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.HasAWG() {
		t.Fatal("в старом файле параметров нет")
	}
	b, _ := json.Marshal(&old)
	if strings.Contains(string(b), "awg") {
		t.Fatalf("пустое поле должно быть omitempty: %s", b)
	}
	// круг: запись и чтение
	acc, err := ParseConf(awgConfHead + "Jc = 4\nI1 = <b 0x01>\n" + awgConfPeer)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(acc)
	var back Account
	if err := json.Unmarshal(b, &back); err != nil || back.AWG["jc"] != "4" || back.AWG["i1"] != "<b 0x01>" {
		t.Fatalf("%v %v", back.AWG, err)
	}
	// ValidateAWG приводит ручной JSON к каноническому виду и отвергает мусор
	h := Account{AWG: map[string]string{"JC": " 05 ", "H1": "1 - 2"}}
	if err := h.ValidateAWG(); err != nil || h.AWG["jc"] != "5" || h.AWG["h1"] != "1-2" {
		t.Fatalf("%v %v", h.AWG, err)
	}
	if err := (&Account{AWG: map[string]string{"zz": "1"}}).ValidateAWG(); err == nil {
		t.Fatal("неизвестный ключ должен отвергаться")
	}
	if err := (&Account{}).ValidateAWG(); err != nil {
		t.Fatal(err)
	}
}

func ownAccount(t *testing.T) *Account {
	t.Helper()
	a, err := ParseConf(awgConfHead + "Jc = 3\nJmin = 10\nJmax = 50\nS1 = 15\nS2 = 18\nH1 = 11\nH2 = 22\nH3 = 33\nH4 = 44-55\nI1 = <b 0xaa><r 8>\nReserved = 1, 2, 3\n" + awgConfPeer)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestEndpointOwnAWG(t *testing.T) {
	a := ownAccount(t)
	for _, mask := range []string{"", "quic", "dns", "stun", "sip"} {
		ep := a.Endpoint(Options{Mask: mask, MaskHost: "example.org", Browser: "firefox"})
		// числа числами, диапазон и I1 строками (как у узлов wireguard)
		for k, want := range map[string]any{"jc": uint64(3), "jmin": uint64(10), "jmax": uint64(50), "s1": uint64(15), "s2": uint64(18),
			"h1": uint64(11), "h2": uint64(22), "h3": uint64(33), "h4": "44-55", "i1": "<b 0xaa><r 8>"} {
			if ep[k] != want {
				t.Errorf("mask=%q: %s = %#v, ожидалось %#v", mask, k, ep[k], want)
			}
		}
		// маска целиком заменена: ни ip/id/ib, ни умолчаний, ни reserved
		for _, k := range []string{"ip", "id", "ib", "s3", "s4", "i2"} {
			if _, ok := ep[k]; ok {
				t.Errorf("mask=%q: лишний ключ %s", mask, k)
			}
		}
		peer := ep["peers"].([]any)[0].(map[string]any)
		if _, ok := peer["reserved"]; ok {
			t.Errorf("mask=%q: reserved не нужен AWG-профилю", mask)
		}
		// сервер из профиля
		if peer["address"] != "203.0.113.7" || peer["port"] != uint16(51820) {
			t.Errorf("mask=%q: сервер %v:%v", mask, peer["address"], peer["port"])
		}
	}
	// адрес и порт, заданные вручную или подбором, главнее профиля; свои AWG-поля те же
	ep := a.Endpoint(Options{Endpoint: "188.114.96.74", Port: 987, Mask: "dns"})
	peer := ep["peers"].([]any)[0].(map[string]any)
	if peer["address"] != "188.114.96.74" || peer["port"] != uint16(987) || ep["jc"] != uint64(3) || ep["i1"] != "<b 0xaa><r 8>" {
		t.Fatalf("%v", ep)
	}
}

// Ключи endpoint'а совпадают с теми, что движок читает из JSON: проверяется разбором тем же кодом, каким узлы wireguard попадают в конфиг.
func TestEndpointOwnAWGMatchesNodeKeys(t *testing.T) {
	a := ownAccount(t)
	ep := a.Endpoint(Options{})
	ob, err := translator.Parse("wireguard://" + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA%3D" + "@203.0.113.7:51820?publickey=AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE%3D&address=10.8.0.2/32" +
		"&jc=3&jmin=10&jmax=50&s1=15&s2=18&h1=11&h2=22&h3=33&h4=44-55&i1=%3Cb+0xaa%3E%3Cr+8%3E")
	if err != nil {
		t.Fatalf("translator.Parse: %v", err)
	}
	node := ob.Opts
	for _, k := range AWGKeys {
		nv, nok := node[k]
		ev, eok := ep[k]
		if nok != eok {
			t.Errorf("%s: у узла %v, у аккаунта %v", k, nok, eok)
			continue
		}
		if nok && nv != ev {
			t.Errorf("%s: узел %#v, аккаунт %#v", k, nv, ev)
		}
	}
}

func TestEndpointWithoutAWGUnchanged(t *testing.T) {
	a := confAccount()
	ep := a.Endpoint(Options{Mask: "quic"})
	if ep["ip"] != "quic" || ep["jc"] != uint32(4) || ep["id"] != "www.google.com" {
		t.Fatalf("маска как раньше: %v", ep)
	}
	if _, ok := ep["i1"]; ok {
		t.Fatal("без своего профиля i1 не задаётся")
	}
	plain := a.Endpoint(Options{})
	if _, ok := plain["jc"]; ok {
		t.Fatal("обычный WireGuard без AWG")
	}
}

func TestWGQuickOwnAWG(t *testing.T) {
	a := ownAccount(t)
	for _, mask := range []string{"", "none", "dns", "quic", "sip"} { // маска не нужна и не строится (в том числе без тега with_awg)
		conf, err := a.WGQuick(ConfOptions{Mask: mask})
		if err != nil {
			t.Fatalf("mask=%q: %v", mask, err)
		}
		for _, want := range []string{"Jc = 3\n", "Jmin = 10\n", "Jmax = 50\n", "S1 = 15\n", "S2 = 18\n", "H1 = 11\n", "H4 = 44-55\n", "I1 = <b 0xaa><r 8>\n", "Endpoint = 203.0.113.7:51820\n"} {
			if !strings.Contains(conf, want) {
				t.Errorf("mask=%q: нет %q:\n%s", mask, want, conf)
			}
		}
		if strings.Contains(conf, "S3") || strings.Contains(conf, "Jc = 4") || strings.Count(conf, "I1 =") != 1 {
			t.Errorf("mask=%q: лишнее или повтор:\n%s", mask, conf)
		}
	}
	// подбор перебирает адрес и порт: они приходят в ConfOptions, свои поля остаются
	conf, err := a.WGQuick(ConfOptions{Mask: "quic", Endpoint: "188.114.97.9", Port: 987})
	if err != nil || !strings.Contains(conf, "Endpoint = 188.114.97.9:987") || !strings.Contains(conf, "Jc = 3\n") {
		t.Fatalf("%v\n%s", err, conf)
	}
	// выгруженный профиль читается обратно теми же полями (круг)
	back, err := ParseConf(conf)
	if err != nil || back.AWG["h4"] != "44-55" || back.AWG["i1"] != "<b 0xaa><r 8>" || back.AWG["jc"] != "3" || len(back.AWG) != len(a.AWG) {
		t.Fatalf("%v %v", back, err)
	}
	// обычный аккаунт: как раньше
	conf, err = confAccount().WGQuick(ConfOptions{Mask: "none"})
	if err != nil || strings.Contains(conf, "Jc") {
		t.Fatalf("%v\n%s", err, conf)
	}
}
