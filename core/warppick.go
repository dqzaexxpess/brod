package core

import (
	"context"
	"sort"

	"brod/warp"
)

// WarpPickOptions — параметры «подобрать и выдать».
type WarpPickOptions struct {
	Top        int              // сколько лучших рабочих профилей вернуть (0 — 5)
	StopAtGood int              // остановить подбор, когда найдено столько рабочих (0 — 12)
	Conf       warp.ConfOptions // что попадёт в выдаваемый .conf помимо адреса, порта, MTU и маски лучшего профиля: имя для dns, Jc, keepalive, IPv4
}

// WarpPick — итог: рабочие профили по убыванию качества и готовый .conf лучшего.
type WarpPick struct {
	Tried  int              `json:"tried"`
	Ranked []WarpScanResult `json:"ranked"`         // только рабочие: сначала устойчивые, среди равных меньшая задержка
	Best   *WarpScanResult  `json:"best,omitempty"` // лучший профиль, его .conf в поле conf
	Conf   string           `json:"conf,omitempty"` // профиль wg-quick (AmneziaWG) с приватным ключом аккаунта: только владельцу
	Note   string           `json:"note,omitempty"`
}

// WarpPick пробует кандидатов на этой сети (как WarpScan, но без применения к самому Brod: настройки и запомненный профиль не меняются),
// перепроверяет лучших для оценки устойчивости и собирает .conf для лучшего. Результат верен для сети, из которой запущен
// подбор: это то, что пропускает провайдер этого компьютера.
func (c *Core) WarpPick(ctx context.Context, opt WarpPickOptions) (WarpPick, error) {
	top := opt.Top
	if top <= 0 {
		top = 5
	}
	stop := opt.StopAtGood
	if stop <= 0 {
		stop = 12
	}
	res, err := c.WarpScan(ctx, WarpScanOptions{StopAtGood: stop})
	if err != nil {
		return WarpPick{}, err
	}
	c.verifyWarpProfiles(ctx, res)
	out := WarpPick{}
	for _, r := range res {
		if r.Class != "skipped" {
			out.Tried++
		}
		if r.OK {
			out.Ranked = append(out.Ranked, r)
		}
	}
	sort.SliceStable(out.Ranked, func(i, j int) bool {
		a, b := out.Ranked[i], out.Ranked[j]
		if a.Stable != b.Stable {
			return a.Stable > b.Stable
		}
		return a.LatencyMs < b.LatencyMs
	})
	if len(out.Ranked) == 0 {
		out.Note = "ни один профиль не ответил: сеть режет WARP целиком или нет связи"
		return out, nil
	}
	best := out.Ranked[0]
	co := opt.Conf
	co.Endpoint, co.Port, co.Mask = best.Profile.Endpoint, best.Profile.Port, best.Profile.Mask
	if best.Profile.MTU != 0 {
		co.MTU = best.Profile.MTU
	}
	if co.MaskDomain == "" {
		co.MaskDomain = c.cfg.WarpMaskHost // та же маска, которой проба прошла
	}
	if co.Browser == "" {
		co.Browser = c.cfg.WarpBrowser
	}
	conf, err := c.WarpProfileConf(co)
	if err != nil {
		return out, err
	}
	out.Best, out.Conf = &best, conf
	if !c.warpAcc.HasAWG() && (best.Profile.Mask == "quic" || best.Profile.Mask == "sip") {
		out.Note = "в файле пакет маски " + best.Profile.Mask + " фиксированный (один на все рукопожатия), в самом Brod он каждый раз новый: если профиль в другом клиенте не поднимется, попробуйте маску dns или none"
	}
	if len(out.Ranked) > top {
		out.Ranked = out.Ranked[:top]
	}
	return out, nil
}
