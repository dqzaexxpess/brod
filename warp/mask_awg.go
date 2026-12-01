//go:build with_awg

package warp

import awgwg "github.com/sagernet/sing-box/transport/wireguard"

// engineI1 — готовый I1 для маски quic или sip от самого движка (патч patches/lx/0012): те же проверки и тот же вид пакета, что у endpoint'а.
func engineI1(mask, domain, browser string) (string, error) {
	s, err := awgwg.MasqueI1(mask, domain, browser)
	if err != nil {
		return "", &ErrConf{"маска " + mask + ": " + err.Error()}
	}
	return s, nil
}
