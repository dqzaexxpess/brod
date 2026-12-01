package engine

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// wrappedEOF повторяет sing-quic quicError: ошибка не равна io.EOF по ==, но errors.Is(err, io.EOF) истинно.
type wrappedEOF struct{ err error }

func (e *wrappedEOF) Error() string { return e.err.Error() }
func (e *wrappedEOF) Unwrap() error { return e.err }

// quicLikeConn отдаёт хвост ответа сервера вместе с обёрнутым EOF одним вызовом Read, как клиент hysteria2 при ответе и FIN в одном пакете.
type quicLikeConn struct {
	net.Conn
	armed bool
}

func (c *quicLikeConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if err == nil && c.armed && n > 0 {
		return n, &wrappedEOF{io.EOF}
	}
	return n, err
}

func tlsGetStatus(t *testing.T, wrap bool) (string, error) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer srv.Close()
	raw, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	q := &quicLikeConn{Conn: raw}
	var c net.Conn = q
	if wrap {
		c = eofConn{q}
	}
	tc := tls.Client(c, &tls.Config{InsecureSkipVerify: true})
	defer tc.Close()
	if err := tc.Handshake(); err != nil {
		t.Fatal(err)
	}
	q.armed = true
	fmt.Fprint(tc, "GET / HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
	b := make([]byte, 4096)
	n, err := tc.Read(b)
	if n > 12 {
		return string(b[:12]), err
	}
	return string(b[:n]), err
}

// Без eofConn обёрнутый EOF вместе с данными превращает чтение через TLS в сбой; с ним ответ читается (регрессия: пробы hysteria2 «Get: EOF»).
func TestEOFConnTLSReadsTailWithWrappedEOF(t *testing.T) {
	if got, err := tlsGetStatus(t, false); err == nil && got != "" {
		t.Skipf("эта версия crypto/tls сама терпит обёрнутый EOF (%q); защита всё равно безвредна", got)
	}
	got, err := tlsGetStatus(t, true)
	if got != "HTTP/1.1 204" {
		t.Fatalf("ответ потерян: %q, ошибка %v", got, err)
	}
}

func TestEOFConnNormalizesOnlyEOF(t *testing.T) {
	boom := fmt.Errorf("boom")
	for _, tc := range []struct{ in, want error }{
		{&wrappedEOF{io.EOF}, io.EOF},
		{io.EOF, io.EOF},
		{boom, boom},
		{nil, nil},
	} {
		c := eofConn{&errConn{err: tc.in}}
		if _, err := c.Read(make([]byte, 1)); err != tc.want {
			t.Fatalf("%v → %v, ожидали %v", tc.in, err, tc.want)
		}
	}
}

type errConn struct {
	net.Conn
	err error
}

func (c *errConn) Read([]byte) (int, error) { return 1, c.err }
