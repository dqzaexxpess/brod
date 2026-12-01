package core

import (
	"fmt"
	"os"
	"strings"
)

// SetWarpAWG задаёт свои параметры AmneziaWG аккаунта WARP руками (ключи jc, jmin, jmax, s1–s4, h1–h4, i1–i5, регистр не важен). Они заменяют
// генерируемую маскировку целиком, как параметры из загруженного .conf (Account.AWG). Пустая карта (или только пустые значения) очищает свои
// параметры и возвращает встроенную маскировку. Аккаунт читается из warp-account.json и пишется обратно целиком (MASQUE-блок сохраняется).
// Ядро не пересоздаётся: после вызова это делает вызывающий (как после ImportWarp). Значения в ошибки не попадают.
func (c *Core) SetWarpAWG(params map[string]string) error {
	acc, err := readWarpAccountFile(c.cfg.WarpAccountFile)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: WARP не настроен: сначала зарегистрируйте или загрузите аккаунт", ErrInvalid)
		}
		return fmt.Errorf("%w: файл аккаунта WARP не читается", ErrInvalid)
	}
	if !acc.HasWireGuard() {
		return fmt.Errorf("%w: в аккаунте нет WireGuard-устройства (только MASQUE): параметры AmneziaWG некуда применить", ErrInvalid)
	}
	next := make(map[string]string, len(params))
	for k, v := range params {
		if strings.TrimSpace(v) == "" {
			continue
		}
		nk := strings.ToLower(strings.TrimSpace(k))
		if _, dup := next[nk]; dup {
			return fmt.Errorf("%w: параметр AmneziaWG %q указан дважды", ErrInvalid, nk)
		}
		next[nk] = v
	}
	acc.AWG = nil
	if len(next) > 0 {
		acc.AWG = next
		if err := acc.ValidateAWG(); err != nil {
			return fmt.Errorf("%w: параметры AmneziaWG: %v", ErrInvalid, err)
		}
	}
	return c.writeWarpAccountFile(acc)
}
