//go:build !with_awg

package warp

// engineI1 без тега with_awg недоступен: пакеты quic и sip строит движок.
func engineI1(mask, domain, browser string) (string, error) {
	return "", &ErrConf{"сборка без тега with_awg: маска " + mask + " недоступна, выберите dns, stun или none"}
}
