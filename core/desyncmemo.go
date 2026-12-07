package core

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"log"
	"strings"
	"time"

	"brod/store"
)

// Память подбора desync по сетям. Профиль, который подбор записал в правило шаблона «Обход DPI без VPN», годится для той сети, где его подбирали:
// у другого провайдера или на мобильной сети тот же приём может не работать, а свой там подобран заранее. Поэтому удачный профиль запоминается
// для сети (как профиль WARP), а при возвращении в сеть записывается в правило обратно. В сети без записи правило не трогается: прежний профиль
// остаётся лучшей догадкой, пока владелец не запустит подбор снова.

func desyncMemoKey(netID string) string {
	h := sha1.Sum([]byte(netID))
	return "desync.net." + hex.EncodeToString(h[:6]) // идентификатор сети содержит адрес шлюза: в базе только хэш
}

// rememberDesync запоминает профиль для текущей сети.
func (c *Core) rememberDesync(d DesyncRule) {
	netID := c.cfg.NetID()
	if !warpNetUsable(netID) {
		return
	}
	b, err := json.Marshal(d)
	if err != nil {
		return
	}
	if err := c.st.SetSetting(desyncMemoKey(netID), string(b)); err != nil {
		log.Printf("desync: профиль сети не запомнен: %v", err)
	}
}

// rememberedDesync читает профиль, запомненный для сети netID.
func (c *Core) rememberedDesync(netID string) (DesyncRule, bool) {
	v, ok, _ := c.st.Setting(desyncMemoKey(netID))
	if !ok || strings.TrimSpace(v) == "" {
		return DesyncRule{}, false
	}
	var d DesyncRule
	if json.Unmarshal([]byte(v), &d) != nil || d.Profile == "" {
		return DesyncRule{}, false
	}
	return d, true
}

// desyncNetTick — период опроса сети (переменная для теста).
var desyncNetTick = 20 * time.Second

// desyncNetLoop при смене сети записывает в правило запомненный для неё профиль desync. Смена засчитывается со второго такта (дребезг сети).
func (c *Core) desyncNetLoop(ctx context.Context) {
	t := time.NewTicker(desyncNetTick)
	defer t.Stop()
	last, pending := c.cfg.NetID(), ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		raw := c.cfg.NetID()
		if !warpNetUsable(raw) || raw == last {
			pending = ""
			continue
		}
		if raw != pending {
			pending = raw
			continue
		}
		last, pending = raw, ""
		c.applyRememberedDesync(raw)
	}
}

// applyRememberedDesync записывает профиль, запомненный для сети netID, в правило шаблона, если он отличается от того, что в правиле уже есть.
func (c *Core) applyRememberedDesync(netID string) {
	d, ok := c.rememberedDesync(netID)
	if !ok {
		return
	}
	if cur, ok := c.currentDesyncRule(); ok && desyncRuleEqual(cur, d) {
		return
	}
	if _, _, err := c.applyDesyncRule(d, "auto"); err != nil {
		log.Printf("desync: профиль сети не применён: %v", err)
		return
	}
	log.Printf("desync: сеть сменилась, применён запомненный для неё профиль")
	c.bus.Publish(store.Event{Kind: EvDesyncNet, Initiator: "auto", Detail: "сеть сменилась: применён профиль обхода DPI, подобранный для неё"})
}

// currentDesyncRule — профиль desync в правиле шаблона «Обход DPI без VPN» (прямое правило); false, если правила или профиля нет.
func (c *Core) currentDesyncRule() (DesyncRule, bool) {
	rs, err := c.RouteRules()
	if err != nil {
		return DesyncRule{}, false
	}
	for _, r := range rs {
		if r.Action == ActionDirect && strings.HasPrefix(r.Title, dpiRulePrefix) && !strings.Contains(r.Title, "QUIC") && r.Desync != nil {
			return *r.Desync, true
		}
	}
	return DesyncRule{}, false
}

func desyncRuleEqual(a, b DesyncRule) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
