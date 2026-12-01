package core

import (
	"errors"
	"fmt"

	"brod/warp"
)

// WarpProfileConf собирает профиль wg-quick (AmneziaWG) из аккаунта WARP для другого клиента (Throne, AmneziaVPN). В профиле приватный ключ
// аккаунта: отдавать только владельцу (маршрут API под onlyUser).
func (c *Core) WarpProfileConf(o warp.ConfOptions) (string, error) {
	if !c.warpOn || c.warpAcc == nil {
		return "", fmt.Errorf("%w: WARP не настроен (нет файла аккаунта)", ErrInvalid)
	}
	if !c.warpAcc.HasWireGuard() {
		return "", errWarpMasqueOnly // у MASQUE нет файла .conf: формата нет
	}
	conf, err := c.warpAcc.WGQuick(o)
	if err != nil {
		var ce *warp.ErrConf
		if errors.As(err, &ce) {
			return "", fmt.Errorf("%w: %v", ErrInvalid, ce)
		}
		return "", err
	}
	return conf, nil
}
