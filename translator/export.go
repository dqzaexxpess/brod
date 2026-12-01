package translator

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// ErrNoExport — для этого протокола или набора параметров ссылка не собирается (остаётся показать параметры подключения).
type ErrNoExport struct{ Why string }

func (e *ErrNoExport) Error() string { return e.Why }

func sget(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func mget(m map[string]any, k string) map[string]any {
	v, _ := m[k].(map[string]any)
	return v
}

func nget(m map[string]any, k string) int {
	switch v := m[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	}
	return 0
}

// ToLink собирает ссылку для «поделиться» из готового outbound (обратное к Parse): vless, vmess, trojan, shadowsocks, hysteria2, wireguard.
// label — название узла (фрагмент после #).
func ToLink(opts map[string]any, label string) (string, error) {
	if sget(opts, "type") == "wireguard" { // WireGuard в sing-box это endpoint: адрес лежит в peers[], а не в server/server_port
		return wireguardLink(opts, label)
	}
	host, port := sget(opts, "server"), nget(opts, "server_port")
	if host == "" || port == 0 {
		return "", &ErrNoExport{"нет адреса сервера"}
	}
	hp := net.JoinHostPort(host, strconv.Itoa(port))
	switch t := sget(opts, "type"); t {
	case "vless", "trojan":
		q := url.Values{}
		if t == "vless" {
			q.Set("encryption", "none")
			if f := sget(opts, "flow"); f != "" {
				q.Set("flow", f)
			}
		}
		exportTLS(q, mget(opts, "tls"))
		if err := exportTransport(q, mget(opts, "transport")); err != nil {
			return "", err
		}
		id := sget(opts, "uuid")
		if t == "trojan" {
			id = sget(opts, "password")
		}
		if id == "" {
			return "", &ErrNoExport{"нет учётных данных"}
		}
		return (&url.URL{Scheme: t, User: url.User(id), Host: hp, RawQuery: q.Encode(), Fragment: label}).String(), nil
	case "vmess":
		tr := mget(opts, "transport")
		q := url.Values{}
		if err := exportTransport(q, tr); err != nil {
			return "", err
		}
		net := q.Get("type")
		switch net {
		case "":
			net = "tcp"
		}
		path := q.Get("path")
		if net == "grpc" {
			path = q.Get("serviceName")
		}
		tlsOn, sni, alpn, fp := "", "", "", ""
		if tl := mget(opts, "tls"); tl != nil && tl["enabled"] == true {
			tlsOn, sni = "tls", sget(tl, "server_name")
			if a, ok := tl["alpn"].([]any); ok {
				var parts []string
				for _, x := range a {
					parts = append(parts, fmt.Sprint(x))
				}
				alpn = strings.Join(parts, ",")
			}
			fp = sget(mget(tl, "utls"), "fingerprint")
		}
		doc := map[string]any{"v": "2", "ps": label, "add": host, "port": strconv.Itoa(port), "id": sget(opts, "uuid"), "aid": strconv.Itoa(nget(opts, "alter_id")),
			"scy": firstNonEmpty(sget(opts, "security"), "auto"), "net": net, "type": "none", "host": q.Get("host"), "path": path, "tls": tlsOn, "sni": sni, "alpn": alpn, "fp": fp}
		b, _ := json.Marshal(doc)
		return "vmess://" + base64.StdEncoding.EncodeToString(b), nil
	case "shadowsocks":
		method, pw := sget(opts, "method"), sget(opts, "password")
		if method == "" || pw == "" {
			return "", &ErrNoExport{"нет метода или пароля"}
		}
		u := "ss://" + base64.RawURLEncoding.EncodeToString([]byte(method+":"+pw)) + "@" + hp
		if p := sget(opts, "plugin"); p != "" {
			plug := p
			if po := sget(opts, "plugin_opts"); po != "" {
				plug += ";" + po
			}
			u += "/?plugin=" + url.QueryEscape(plug)
		}
		if label != "" {
			u += "#" + url.PathEscape(label)
		}
		return u, nil
	case "hysteria2":
		q := url.Values{}
		if tl := mget(opts, "tls"); tl != nil {
			if s := sget(tl, "server_name"); s != "" {
				q.Set("sni", s)
			}
			if tl["insecure"] == true {
				q.Set("insecure", "1")
			}
		}
		if ob := mget(opts, "obfs"); ob != nil {
			q.Set("obfs", sget(ob, "type"))
			q.Set("obfs-password", sget(ob, "password"))
		}
		pw := sget(opts, "password")
		if pw == "" {
			return "", &ErrNoExport{"нет пароля"}
		}
		return (&url.URL{Scheme: "hysteria2", User: url.User(pw), Host: hp, RawQuery: q.Encode(), Fragment: label}).String(), nil
	default:
		return "", &ErrNoExport{"для протокола «" + t + "» ссылка не поддерживается"}
	}
}

func exportTLS(q url.Values, tl map[string]any) {
	if tl == nil || tl["enabled"] != true {
		q.Set("security", "none")
		return
	}
	if re := mget(tl, "reality"); re != nil && re["enabled"] == true {
		q.Set("security", "reality")
		q.Set("pbk", sget(re, "public_key"))
		if s := sget(re, "short_id"); s != "" {
			q.Set("sid", s)
		}
	} else {
		q.Set("security", "tls")
	}
	if s := sget(tl, "server_name"); s != "" {
		q.Set("sni", s)
	}
	if fp := sget(mget(tl, "utls"), "fingerprint"); fp != "" {
		q.Set("fp", fp)
	}
	if tl["insecure"] == true {
		q.Set("allowInsecure", "1")
	}
	if a, ok := tl["alpn"].([]any); ok && len(a) > 0 {
		var parts []string
		for _, x := range a {
			parts = append(parts, fmt.Sprint(x))
		}
		q.Set("alpn", strings.Join(parts, ","))
	} else if a, ok := tl["alpn"].([]string); ok && len(a) > 0 {
		q.Set("alpn", strings.Join(a, ","))
	}
}

func exportTransport(q url.Values, tr map[string]any) error {
	if tr == nil {
		q.Set("type", "tcp")
		return nil
	}
	switch t := sget(tr, "type"); t {
	case "ws":
		q.Set("type", "ws")
		p := sget(tr, "path")
		if ed := nget(tr, "max_early_data"); ed > 0 {
			sep := "?"
			if strings.Contains(p, "?") {
				sep = "&"
			}
			p += sep + "ed=" + strconv.Itoa(ed)
		}
		q.Set("path", p)
		if h := mget(tr, "headers"); h != nil && sget(h, "Host") != "" {
			q.Set("host", sget(h, "Host"))
		}
	case "grpc":
		q.Set("type", "grpc")
		q.Set("serviceName", sget(tr, "service_name"))
	case "httpupgrade":
		q.Set("type", "httpupgrade")
		q.Set("path", sget(tr, "path"))
		if h := sget(tr, "host"); h != "" {
			q.Set("host", h)
		}
	case "http":
		q.Set("type", "http")
		q.Set("path", sget(tr, "path"))
		if h, ok := tr["host"].([]any); ok && len(h) > 0 {
			q.Set("host", fmt.Sprint(h[0]))
		} else if h, ok := tr["host"].([]string); ok && len(h) > 0 {
			q.Set("host", h[0])
		}
	case "xhttp":
		q.Set("type", "xhttp")
		q.Set("mode", sget(tr, "mode"))
		q.Set("path", sget(tr, "path"))
		if h := sget(tr, "host"); h != "" {
			q.Set("host", h)
		}
	case "raw":
		q.Set("type", "tcp")
		q.Set("headerType", "http")
		join := func(k string) string {
			var parts []string
			switch v := tr[k].(type) {
			case []any:
				for _, x := range v {
					parts = append(parts, fmt.Sprint(x))
				}
			case []string:
				parts = v
			}
			return strings.Join(parts, ",")
		}
		if h := join("host"); h != "" {
			q.Set("host", h)
		}
		if p := join("path"); p != "" {
			q.Set("path", p)
		}
	default:
		return &ErrNoExport{"транспорт «" + t + "» ссылкой не передаётся"}
	}
	return nil
}

// wireguardLink собирает wireguard://PRIVATE@host:port?publickey=…&address=…&mtu=… (формат v2rayN/Nekobox, обратный parseWireGuard)
// из endpoint'а WireGuard или AmneziaWG: адрес сервера берётся из первого пира. Параметры AmneziaWG (Jc, Jmin, Jmax, S1–S4, H1–H4, I1–I5)
// и keepalive идут в ссылку. AllowedIPs не передаются: разбор всегда ставит 0.0.0.0/0 и ::/0, как и в wg-quick импорте.
func wireguardLink(opts map[string]any, label string) (string, error) {
	var peer map[string]any
	switch ps := opts["peers"].(type) {
	case []any:
		if len(ps) > 0 {
			peer, _ = ps[0].(map[string]any)
		}
	case []map[string]any:
		if len(ps) > 0 {
			peer = ps[0]
		}
	}
	host, port := sget(peer, "address"), nget(peer, "port")
	if host == "" || port == 0 {
		return "", &ErrNoExport{"нет адреса сервера"}
	}
	priv, pub := sget(opts, "private_key"), sget(peer, "public_key")
	if priv == "" || pub == "" {
		return "", &ErrNoExport{"нет ключей WireGuard"}
	}
	var addrs []string
	switch a := opts["address"].(type) {
	case []string:
		addrs = a
	case []any:
		for _, x := range a {
			if s, ok := x.(string); ok && s != "" {
				addrs = append(addrs, s)
			}
		}
	case string:
		if a != "" {
			addrs = []string{a}
		}
	}
	if len(addrs) == 0 {
		return "", &ErrNoExport{"нет адреса интерфейса WireGuard"}
	}
	q := map[string]string{"publickey": pub, "address": strings.Join(addrs, ",")}
	if n := nget(opts, "mtu"); n > 0 {
		q["mtu"] = strconv.Itoa(n)
	}
	if v := sget(peer, "pre_shared_key"); v != "" {
		q["presharedkey"] = v
	}
	if n := nget(peer, "persistent_keepalive_interval"); n > 0 {
		q["keepalive"] = strconv.Itoa(n)
	}
	var rs []string
	switch r := peer["reserved"].(type) {
	case []uint8:
		for _, b := range r {
			rs = append(rs, strconv.Itoa(int(b)))
		}
	case []any:
		for _, x := range r {
			if f, ok := x.(float64); ok {
				rs = append(rs, strconv.Itoa(int(f)))
			}
		}
	}
	if len(rs) == 3 {
		q["reserved"] = strings.Join(rs, ",")
	}
	for _, k := range awgKeys {
		switch v := opts[k].(type) {
		case string:
			if v != "" {
				q[k] = v
			}
		case uint64:
			q[k] = strconv.FormatUint(v, 10)
		case float64:
			q[k] = strconv.FormatInt(int64(v), 10)
		case int:
			q[k] = strconv.Itoa(v)
		}
	}
	hostPart := host
	if strings.Contains(host, ":") {
		hostPart = "[" + host + "]"
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	qs := make([]string, 0, len(keys))
	for _, k := range keys {
		qs = append(qs, k+"="+url.QueryEscape(q[k])) // у I1–I5 есть пробелы и угловые скобки, у ключей «+» и «/»
	}
	link := "wireguard://" + url.QueryEscape(priv) + "@" + hostPart + ":" + strconv.Itoa(port) + "?" + strings.Join(qs, "&")
	if label != "" {
		link += "#" + url.PathEscape(label)
	}
	return link, nil
}
