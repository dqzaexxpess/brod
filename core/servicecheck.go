package core

import (
	"context"
	"errors"
	"fmt"

	"brod/prober"
	"brod/store"
)

// ErrServiceCheckBusy — проверка сервисов уже идёт (одна за раз: она делает около десятка запросов через выход).
var ErrServiceCheckBusy = errors.New("проверка сервисов уже идёт")

// ServiceCheckNow проверяет, какие сервисы открываются через текущий активный выход (узел, WARP или прямой выход), и определяет
// тип адреса выхода. Идёт через тот же outbound, по которому течёт трафик, поэтому результат относится именно к нему.
// Ничего не сохраняет: результат нужен сейчас и быстро устаревает.
func (c *Core) ServiceCheckNow(ctx context.Context) (prober.ServiceReport, error) {
	var zero prober.ServiceReport
	c.mu.Lock()
	sel := c.selected[store.ScopeActive]
	c.mu.Unlock()
	if sel == "" {
		return zero, fmt.Errorf("%w: активного узла нет", ErrNoNode)
	}
	if !c.svcBusy.CompareAndSwap(false, true) {
		return zero, ErrServiceCheckBusy
	}
	defer c.svcBusy.Store(false)
	p, err := c.eng.Existing(OutActive)
	if err != nil {
		return zero, fmt.Errorf("активный выход не работает (VPN выключен?): %w", err)
	}
	defer p.Close()
	rep := c.cfg.ServiceCheck(ctx, p)
	return rep, ctx.Err()
}
