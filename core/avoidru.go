package core

import (
	"strings"

	"brod/store"
)

// SetAvoidRU — «не переключаться автоматически на узлы в России» (1 или 0, по умолчанию 1). Выход в России не открывает заблокированное,
// поэтому автоматика (лучший узел, автозамена при деградации, горячий резерв, альтернативы, автоперенос цели) такие узлы не выбирает.
// Узел с неизвестной страной выхода не исключается. Явный выбор пользователя (Connect, brodctl connect) работает всегда.
const SetAvoidRU = "connect.avoid_ru"

// AvoidRU — включена ли настройка (при отсутствии записи — да).
func (c *Core) AvoidRU() bool {
	v, ok, _ := c.st.Setting(SetAvoidRU)
	return !ok || v != "0"
}

// ruExitNodes — узлы, у которых выход определён как российский (по сведениям о выходе; без сведений узла в наборе нет).
func (c *Core) ruExitNodes() map[string]bool {
	infos, err := c.st.ExitInfos()
	out := map[string]bool{}
	if err != nil {
		return out
	}
	for id, r := range infos {
		if strings.EqualFold(strings.TrimSpace(r.Country), "RU") {
			out[id] = true
		}
	}
	return out
}

// withoutAvoidedRU убирает из списка кандидатов автоматики узлы с выходом в России, если настройка включена. Порядок сохраняется.
func (c *Core) withoutAvoidedRU(in []store.NodeRec) []store.NodeRec {
	if len(in) == 0 || !c.AvoidRU() {
		return in
	}
	ru := c.ruExitNodes()
	if len(ru) == 0 {
		return in
	}
	out := make([]store.NodeRec, 0, len(in))
	for _, n := range in {
		if !ru[n.ID] {
			out = append(out, n)
		}
	}
	return out
}
