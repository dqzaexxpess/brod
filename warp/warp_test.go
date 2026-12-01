package warp

import "testing"

// IPv4Only: ни IPv6-адреса интерфейса, ни ::/0 в allowed_ips (Windows: отправка на IPv6 через udp4 падала в wsasendmsg).
func TestEndpointIPv4Only(t *testing.T) {
	a := &Account{PrivateKey: "k", PeerPublicKey: "p", AddrV4: "172.16.0.2", AddrV6: "fd01::2"}
	full := a.Endpoint(Options{Mask: "none"})
	if got := full["address"].([]string); len(got) != 2 {
		t.Fatalf("обычный режим: %v", got)
	}
	v4 := a.Endpoint(Options{IPv4Only: true})
	if got := v4["address"].([]string); len(got) != 1 || got[0] != "172.16.0.2/32" {
		t.Fatalf("IPv4Only: адреса %v", got)
	}
	peer := v4["peers"].([]any)[0].(map[string]any)
	if got := peer["allowed_ips"].([]string); len(got) != 1 || got[0] != "0.0.0.0/0" {
		t.Fatalf("IPv4Only: allowed_ips %v", got)
	}
}

// Маска dns: без своего домена в запросе стоит известный домен, а не случайный псевдодомен движка (на нём провайдер с фильтром по именам
// режет рукопожатие); свой домен приоритетнее; quic и стандартный WireGuard не меняются.
func TestEndpointDNSMaskDefaultDomain(t *testing.T) {
	a := &Account{PrivateKey: "k", PeerPublicKey: "p", AddrV4: "172.16.0.2"}
	if ep := a.Endpoint(Options{Mask: "dns"}); ep["ip"] != "dns" || ep["id"] != "yandex.ru" {
		t.Fatalf("dns без домена: ip=%v id=%v", ep["ip"], ep["id"])
	}
	if ep := a.Endpoint(Options{Mask: "dns", MaskHost: "example.org"}); ep["id"] != "example.org" {
		t.Fatalf("свой домен потерян: %v", ep["id"])
	}
	if ep := a.Endpoint(Options{Mask: "quic"}); ep["id"] != "www.google.com" || ep["ib"] != "chrome" {
		t.Fatalf("quic: id=%v ib=%v", ep["id"], ep["ib"])
	}
	if ep := a.Endpoint(Options{Mask: "stun"}); ep["ip"] != "stun" {
		t.Fatalf("stun: %v", ep["ip"])
	} else if _, has := ep["id"]; has {
		t.Fatalf("stun без домена не должен получать id: %v", ep["id"])
	}
	if ep := a.Endpoint(Options{}); ep["ip"] != nil || ep["id"] != nil {
		t.Fatalf("обычный WireGuard получил маску: %v", ep)
	}
}
