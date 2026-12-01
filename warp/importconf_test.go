package warp

import (
	"strings"
	"testing"
)

// Ключи фиктивные (32 нулевых байта и 0x01…, base64).
const (
	fakePriv = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	fakePeer = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
)

func TestParseConfWARP(t *testing.T) {
	conf := "\xef\xbb\xbf# wgcf\r\n[Interface]\r\nPrivateKey = " + fakePriv + "\r\nAddress = 172.16.0.2/32, 2606:4700:110:8a36::2/128\r\nDNS = 1.1.1.1\r\nMTU = 1280\r\nPostUp = rm -rf /\r\n[Peer]\r\nPublicKey = " + fakePeer + "\r\nAllowedIPs = 0.0.0.0/0\r\nEndpoint = engage.cloudflareclient.com:2408\r\n[Peer]\r\nPublicKey = другой\r\n"
	a, err := ParseConf(conf)
	if err != nil {
		t.Fatal(err)
	}
	if a.PrivateKey != fakePriv || a.PeerPublicKey != fakePeer || a.AddrV4 != "172.16.0.2" || a.AddrV6 != "2606:4700:110:8a36::2" || a.EndpointHost != "engage.cloudflareclient.com:2408" {
		t.Fatalf("поля: %+v", a)
	}
	if a.PublicKey == "" || a.Reserved() != nil {
		t.Fatalf("публичный ключ выводится из приватного, reserved не задан: %+v", a)
	}
	// аккаунт годится для построения endpoint'а
	if ep := a.Endpoint(Options{}); ep["private_key"] != fakePriv {
		t.Fatalf("endpoint: %v", ep)
	}
}

func TestParseConfReserved(t *testing.T) {
	a, err := ParseConf("[Interface]\nPrivateKey=" + fakePriv + "\nAddress=10.0.0.2/32\nReserved = 1, 2, 3\n[Peer]\nPublicKey=" + fakePeer + "\nEndpoint=1.2.3.4:2408\n")
	if err != nil {
		t.Fatal(err)
	}
	if r := a.Reserved(); len(r) != 3 || r[0] != 1 || r[2] != 3 {
		t.Fatalf("reserved: %v", r)
	}
}

func TestParseConfErrors(t *testing.T) {
	base := func(priv, addr, peer string) string {
		return "[Interface]\nPrivateKey=" + priv + "\nAddress=" + addr + "\n[Peer]\nPublicKey=" + peer + "\nEndpoint=1.2.3.4:1\n"
	}
	for name, c := range map[string]string{
		"пусто":          "",
		"нет пира":       "[Interface]\nPrivateKey=" + fakePriv + "\nAddress=10.0.0.2/32\n",
		"ключ короткий":  base("AAAA", "10.0.0.2/32", fakePeer),
		"ключ пира":      base(fakePriv, "10.0.0.2/32", "!!!"),
		"нет IPv4":       base(fakePriv, "fd00::2/128", fakePeer),
		"адрес не адрес": base(fakePriv, "abc", fakePeer),
	} {
		_, err := ParseConf(c)
		if err == nil {
			t.Errorf("%s: принято", name)
		} else if strings.Contains(err.Error(), fakePriv) {
			t.Errorf("%s: ключ в ошибке", name)
		}
	}
}
