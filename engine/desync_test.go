package engine

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"net"
	"testing"
	"time"
)

// TestDesyncSplitsClientHello: правило route-options с объектом desync (патч движка 0015) режет ClientHello, и приёмник получает его целым,
// но по частям. Проверка на реальном движке по лупбеку: разрез по sni_mid и по абсолютному смещению, паузы между кусками; имя сайта не должно
// уместиться ни в одном куске целиком.
func TestDesyncSplitsClientHello(t *testing.T) {
	const sni = "blocked.example.com"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	target := ln.Addr().(*net.TCPAddr).Port
	type result struct {
		chunks [][]byte
	}
	got := make(chan result, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		var chunks [][]byte
		buf := make([]byte, 65535)
		c.SetReadDeadline(time.Now().Add(1200 * time.Millisecond))
		for {
			n, err := c.Read(buf)
			if n > 0 {
				chunks = append(chunks, append([]byte(nil), buf[:n]...))
			}
			if err != nil {
				break
			}
		}
		got <- result{chunks}
	}()
	in := freePort()
	cfg := fmt.Sprintf(`{"log":{"level":"error"},
 "inbounds":[{"type":"mixed","tag":"in","listen":"127.0.0.1","listen_port":%d}],
 "outbounds":[{"type":"direct","tag":"direct"}],
 "route":{"rules":[{"action":"sniff"},{"port":[%d],"outbound":"direct","desync":{"split":["4","sni_mid"],"pause_min_ms":30,"pause_max_ms":60}}],"final":"direct"}}`, in, target)
	e, err := NewFromJSON("error", []byte(cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	var pc net.Conn
	for i := 0; i < 20; i++ { // вход поднимается асинхронно
		if pc, err = net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", in)); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	pc.SetDeadline(time.Now().Add(3 * time.Second))
	fmt.Fprintf(pc, "CONNECT 127.0.0.1:%d HTTP/1.1\r\nHost: 127.0.0.1:%d\r\n\r\n", target, target)
	reply := make([]byte, 128)
	if _, err := pc.Read(reply); err != nil {
		t.Fatal(err)
	}
	_ = tls.Client(pc, &tls.Config{ServerName: sni, InsecureSkipVerify: true}).Handshake()
	r := <-got
	if len(r.chunks) < 3 {
		t.Fatalf("ClientHello пришёл %d кусками, ожидалось не меньше 3 (два разреза)", len(r.chunks))
	}
	all := bytes.Join(r.chunks, nil)
	if len(all) < 5 || all[0] != 0x16 || !bytes.Contains(all, []byte(sni)) {
		t.Fatal("склеенные куски не дают ClientHello с именем сайта")
	}
	for i, c := range r.chunks {
		if bytes.Contains(c, []byte(sni)) {
			t.Fatalf("имя сайта целиком в куске %d из %d: разрез по sni_mid не сработал", i, len(r.chunks))
		}
	}
}
