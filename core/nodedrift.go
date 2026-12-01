package core

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"log"
	"strconv"
	"time"

	"brod/store"
)

// Подписка обновилась, пока работает ядро: узлы, зарегистрированные в движке (активный и узлы целей), он держит с параметрами на момент
// регистрации. Если источник сменил параметры узла при том же идентификаторе (ключ дедупликации не включает SNI, путь, ключи Reality и т. п.),
// движок продолжал бы ходить по старым до ручного переподключения. Здесь после каждого обновления сравниваем отпечаток зарегистрированных
// параметров с базой:
//   - параметры изменились → просим владельца ядра пересоздать его (OnNodeChanged; новое ядро читает узлы из базы), не чаще NodeRestartMin;
//   - узел пропал из всех источников (или удалён из базы) → автоматической замены нет (узел мог остаться рабочим), но запускается
//     подтверждающая проверка: если узел действительно мёртв, дальше работает обычная деградация (событие, альтернативы, degrade.action).
// Об обоих случаях публикуется событие node-changed (уведомление). Узлы-цепочки не сверяются: их звенья хранятся копией в записи цепочки.

// settingNodeRestartAt — когда в последний раз запрошен перезапуск из-за смены параметров узла (unix-секунды). Хранится в базе, а не в ядре:
// ядро пересоздаётся именно этим перезапуском, и память о нём пропала бы вместе с ним (отсюда была бы петля при источнике, чьи параметры «мигают»).
const settingNodeRestartAt = "refresh.node_restart_at"

// defaultNodeRestartMin — минимальный промежуток между перезапусками из-за смены параметров узла.
const defaultNodeRestartMin = 5 * time.Minute

// nodeSig — отпечаток того, что регистрируется в движке из записи узла.
func nodeSig(rec store.NodeRec) string {
	h := sha1.New()
	h.Write(rec.Opts)
	if rec.Endpoint {
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// noteRegSig запоминает отпечаток зарегистрированных параметров узла. Вызывать под c.mu.
func (c *Core) noteRegSig(id string, rec store.NodeRec) {
	if c.regSig == nil {
		c.regSig = map[string]string{}
	}
	c.regSig[id] = nodeSig(rec)
	if !rec.Present { // узел уже выбран пропавшим из источников: об этом не объявляем при каждом обновлении
		if c.driftGone == nil {
			c.driftGone = map[string]bool{}
		}
		c.driftGone[id] = true
	}
}

// NodeChange — итог сверки зарегистрированных узлов с базой.
type nodeDrift struct {
	changed []string // параметры изменились
	gone    []string // пропали из источников или из базы
}

// scanNodeDrift сверяет узлы в движке с базой.
func (c *Core) scanNodeDrift() (d nodeDrift, scopes map[string][]string) {
	c.mu.Lock()
	reg := map[string]string{}
	scopes = map[string][]string{} // узел → области, где он выбран
	for scope, id := range c.selected {
		if id == "" || id == store.SelWarp || id == store.SelDirect {
			continue
		}
		if _, ok := c.reg[id]; !ok {
			continue
		}
		scopes[id] = append(scopes[id], scope)
		reg[id] = c.regSig[id]
	}
	c.mu.Unlock()
	for id, sig := range reg {
		rec, err := c.st.Node(id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			d.gone = append(d.gone, id)
		case err != nil:
			continue // база недоступна: ничего не решаем
		case isChain(rec):
			continue
		case !rec.Present:
			d.gone = append(d.gone, id)
		case sig != "" && nodeSig(rec) != sig:
			d.changed = append(d.changed, id)
		}
	}
	return d, scopes
}

// checkNodeDrift вызывается после обновления подписок.
func (c *Core) checkNodeDrift() {
	if c.baseCtx == nil || c.baseCtx.Err() != nil {
		return
	}
	d, scopes := c.scanNodeDrift()

	// пропавшие: один раз за пропажу; вернувшийся узел снова может быть объявлен
	c.mu.Lock()
	if c.driftGone == nil {
		c.driftGone = map[string]bool{}
	}
	goneNow := map[string]bool{}
	var announce []string
	for _, id := range d.gone {
		goneNow[id] = true
		if !c.driftGone[id] {
			announce = append(announce, id)
		}
	}
	c.driftGone = goneNow
	c.mu.Unlock()
	for _, id := range announce {
		c.bus.Publish(store.Event{Kind: EvNodeChanged, Initiator: "auto", Node: id, Detail: detail(map[string]any{"change": "gone"})})
		for _, scope := range scopes[id] {
			c.confirmGone(scope)
		}
	}

	if len(d.changed) > 0 {
		c.requestNodeRestart(d.changed)
	}
}

// confirmGone запускает подтверждающую проверку области, чей узел пропал из источников; провал K раз подряд ведёт обычную деградацию.
func (c *Core) confirmGone(scope string) {
	if scope == store.ScopeActive {
		c.confirm("active", func(ctx context.Context) (bool, bool) {
			r, err := c.ProbeActive(ctx)
			return r.OK, err == nil
		})
		return
	}
	id := scope[len("target:"):]
	if _, err := c.st.Target(id); err != nil || c.currentOf(id) == "" {
		return
	}
	c.confirm(scope, func(ctx context.Context) (bool, bool) {
		r, err := c.ProbeTarget(ctx, id)
		return r.OK, err == nil
	})
}

// requestNodeRestart просит владельца ядра пересоздать его; чаще NodeRestartMin не бывает (повторная попытка — по таймеру, пока расхождение остаётся).
func (c *Core) requestNodeRestart(ids []string) {
	if c.cfg.OnNodeChanged == nil {
		log.Printf("параметры узлов %v изменились при обновлении, но перезапуск ядра не подключён", ids)
		return
	}
	min := c.cfg.NodeRestartMin
	if min == 0 {
		min = defaultNodeRestartMin
	}
	now := c.cfg.Now()
	if v, ok, _ := c.st.Setting(settingNodeRestartAt); ok {
		if sec, err := strconv.ParseInt(v, 10, 64); err == nil {
			if wait := time.Unix(sec, 0).Add(min).Sub(now); wait > 0 {
				c.scheduleDriftRecheck(wait)
				return
			}
		}
	}
	if err := c.st.SetSetting(settingNodeRestartAt, strconv.FormatInt(now.Unix(), 10)); err != nil {
		// без записи не отличить повтор от первого раза: перезапуск без ограничения частоты хуже, чем без перезапуска
		c.bus.Publish(store.Event{Kind: EvError, Initiator: "auto", Detail: "перезапуск из-за смены узла не запрошен: " + err.Error()})
		return
	}
	for _, id := range ids {
		c.bus.Publish(store.Event{Kind: EvNodeChanged, Initiator: "auto", Node: id, Detail: detail(map[string]any{"change": "params"})})
	}
	go c.cfg.OnNodeChanged()
}

// scheduleDriftRecheck повторяет сверку через wait; одна отложенная сверка за раз, при остановке ядра она отменяется.
func (c *Core) scheduleDriftRecheck(wait time.Duration) {
	if !c.driftTimer.CompareAndSwap(false, true) {
		return
	}
	c.goLoop("node-drift", func() {
		defer c.driftTimer.Store(false)
		t := time.NewTimer(wait + time.Second)
		defer t.Stop()
		select {
		case <-t.C:
			c.checkNodeDrift()
		case <-c.baseCtx.Done():
		}
	})
}
