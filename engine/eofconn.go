package engine

import (
	"errors"
	"io"
	"net"
	"strings"
)

// eofConn приводит «обёрнутый» конец потока к самому io.EOF. Клиентское соединение hysteria2/tuic (sing-quic) оборачивает любую ошибку
// чтения в *quicError, в том числе io.EOF, и нередко отдаёт последние данные вместе с этим EOF одним вызовом Read (ответ сервера и FIN
// пришли в одном QUIC-пакете). crypto/tls (bytes.Buffer.ReadFrom) и net/http сравнивают ошибку через ==, а не errors.Is: обёрнутый EOF
// они считают сбоем и выбрасывают уже полученные данные, поэтому HTTP/1.1 через узел hysteria2 падал «Get: EOF», хотя TLS-рукопожатие
// проходило, а HTTP/2 и боевой путь (там sing сравнивает через errors.Is) работали. Итог: все пробы узлов hysteria2/tuic были ложно мёртвыми.
type eofConn struct{ net.Conn }

func (c eofConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if err != nil && err != io.EOF && errors.Is(err, io.EOF) {
		err = io.EOF
	}
	return n, err
}

// streamNetwork — сетевые имена потоковых соединений; пакетные (udp) оборачивать не нужно.
func streamNetwork(network string) bool { return strings.HasPrefix(network, "tcp") }
