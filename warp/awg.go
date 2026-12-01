package warp

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// AWGKeys — параметры AmneziaWG в [Interface], в порядке записи в .conf. Совпадают с ключами wireguard-endpoint'а движка (option.AmneziaWGOptions:
// jc, jmin, jmax, s1–s4, h1–h4, i1–i5) и с translator.awgKeys.
var AWGKeys = []string{"jc", "jmin", "jmax", "s1", "s2", "s3", "s4", "h1", "h2", "h3", "h4", "i1", "i2", "i3", "i4", "i5"}

// awgMax — те же верхние границы, что у узлов wireguard (translator.awgMax): движок их не проверяет, а jc и jmax задают размер выделения на
// каждое рукопожатие.
var awgMax = map[string]uint64{"jc": 256, "jmin": 4096, "jmax": 4096, "s1": 4096, "s2": 4096, "s3": 4096, "s4": 4096}

const awgMaxI = 4096 // длина значения I1–I5 (строка спецификации пакета)

var awgLabel = map[string]string{"jc": "Jc", "jmin": "Jmin", "jmax": "Jmax", "s1": "S1", "s2": "S2", "s3": "S3", "s4": "S4",
	"h1": "H1", "h2": "H2", "h3": "H3", "h4": "H4", "i1": "I1", "i2": "I2", "i3": "I3", "i4": "I4", "i5": "I5"}

// HasAWG — у аккаунта свои параметры AmneziaWG (из загруженного .conf): они заменяют генерируемую маску целиком.
func (a *Account) HasAWG() bool { return a != nil && len(a.AWG) > 0 }

// ValidateAWG проверяет и приводит к каноническому виду параметры AmneziaWG аккаунта (ключи в нижнем регистре, числа без нулей слева, диапазон
// H без пробелов). Неизвестный ключ, пустое значение и выход за границы — ошибка; значения в тексте ошибки не показываются целиком.
func (a *Account) ValidateAWG() error {
	if a == nil || len(a.AWG) == 0 {
		return nil
	}
	out := make(map[string]string, len(a.AWG))
	for k, v := range a.AWG {
		nk := strings.ToLower(strings.TrimSpace(k))
		nv, err := normAWG(nk, v)
		if err != nil {
			return err
		}
		out[nk] = nv
	}
	a.AWG = out
	return nil
}

func normAWG(k, v string) (string, error) {
	v = strings.TrimSpace(v)
	switch {
	case awgMax[k] > 0:
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil || n > awgMax[k] {
			return "", fmt.Errorf("%s: нужно целое от 0 до %d", awgLabel[k], awgMax[k])
		}
		return strconv.FormatUint(n, 10), nil
	case len(k) == 2 && k[0] == 'h' && k[1] >= '1' && k[1] <= '4':
		parts := strings.Split(v, "-")
		if len(parts) > 2 {
			return "", fmt.Errorf("%s: не uint32 и не диапазон", awgLabel[k])
		}
		var nums []uint64
		for _, p := range parts {
			n, err := strconv.ParseUint(strings.TrimSpace(p), 10, 32)
			if err != nil {
				return "", fmt.Errorf("%s: не uint32 и не диапазон", awgLabel[k])
			}
			nums = append(nums, n)
		}
		if len(nums) == 2 {
			if nums[1] < nums[0] {
				return "", fmt.Errorf("%s: диапазон наоборот", awgLabel[k])
			}
			return fmt.Sprintf("%d-%d", nums[0], nums[1]), nil
		}
		return strconv.FormatUint(nums[0], 10), nil
	case len(k) == 2 && k[0] == 'i' && k[1] >= '1' && k[1] <= '5':
		if v == "" || len(v) > awgMaxI {
			return "", fmt.Errorf("%s: пусто или длиннее %d байт", awgLabel[k], awgMaxI)
		}
		return v, nil
	}
	return "", fmt.Errorf("неизвестный параметр AmneziaWG %q", k)
}

// awgFromSection выбирает параметры AmneziaWG из разобранной секции [Interface] (ключи уже в нижнем регистре). Пустые значения пропускаются.
func awgFromSection(iface map[string]string) (map[string]string, error) {
	var out map[string]string
	for _, k := range AWGKeys {
		v := strings.TrimSpace(iface[k])
		if v == "" {
			continue
		}
		nv, err := normAWG(k, v)
		if err != nil {
			return nil, err
		}
		if out == nil {
			out = map[string]string{}
		}
		out[k] = nv
	}
	return out, nil
}

// awgEndpointFields добавляет собственные параметры AmneziaWG в JSON endpoint'а: числа числами, диапазоны H и пакеты I строками (как у узлов
// wireguard, translator.parseWireGuard).
func (a *Account) awgEndpointFields(ep map[string]any) {
	for _, k := range AWGKeys {
		v, ok := a.AWG[k]
		if !ok || v == "" {
			continue
		}
		if n, err := strconv.ParseUint(v, 10, 32); err == nil && k[0] != 'i' {
			ep[k] = n
		} else {
			ep[k] = v
		}
	}
}

// AWGLine — краткая строка параметров для окна: «Jc 4, Jmin 40, Jmax 70, S1 0, S2 0, I1» (значения I1–I5 длинные и не показываются).
func (a *Account) AWGLine() string {
	var parts []string
	for _, k := range AWGKeys {
		v, ok := a.AWG[k]
		if !ok {
			continue
		}
		if k[0] == 'i' {
			parts = append(parts, awgLabel[k])
		} else {
			parts = append(parts, awgLabel[k]+" "+v)
		}
	}
	return strings.Join(parts, ", ")
}

// ConfEndpoint — сервер из загруженного .conf («host:port» или только host); для аккаунта, зарегистрированного самим Brod, не используется.
func (a *Account) ConfEndpoint() (host string, port uint16) {
	ep := strings.TrimSpace(a.EndpointHost)
	if ep == "" {
		return "", 0
	}
	h, p, err := net.SplitHostPort(ep)
	if err != nil {
		if strings.ContainsAny(ep, " \t[]") {
			return "", 0
		}
		return strings.Trim(ep, "[]"), 0
	}
	n, _ := strconv.ParseUint(p, 10, 16)
	return h, uint16(n)
}
