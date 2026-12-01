package store

import (
	"testing"
	"time"
)

// SampleNodes без узлов WireGuard с IPv6-адресом: при отсутствии IPv6 у хоста их проба заведомо провалится.
func TestSampleNodesSkipV6WG(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	wg6 := NodeRec{ID: NodeID("wg6"), Class: "wireguard", Proto: "wireguard", Endpoint: true, Server: "2606:4700:d1::1", Port: 2408, Opts: []byte(`{}`)}
	wg4 := NodeRec{ID: NodeID("wg4"), Class: "wireguard", Proto: "wireguard", Endpoint: true, Server: "162.159.192.1", Port: 2408, Opts: []byte(`{}`)}
	vl6 := NodeRec{ID: NodeID("vl6"), Class: "vless/tcp/tls", Proto: "vless", Server: "2001:db8::1", Port: 443, Opts: []byte(`{}`)}
	if err := s.UpsertNodes("src", 1, []NodeRec{wg6, wg4, vl6}, now); err != nil {
		t.Fatal(err)
	}
	ids := func(skip bool) map[string]bool {
		got, err := s.SampleNodes(10, 6, skip)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]bool{}
		for _, n := range got {
			m[n.ID] = true
		}
		return m
	}
	all := ids(false)
	if !all[wg6.ID] || !all[wg4.ID] || !all[vl6.ID] {
		t.Fatalf("без фильтра ждали все три: %v", all)
	}
	sk := ids(true)
	if sk[wg6.ID] || !sk[wg4.ID] || !sk[vl6.ID] {
		t.Fatalf("с фильтром WG с IPv6 уходит, остальные остаются: %v", sk)
	}
}
