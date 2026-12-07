package engine

// Варианты QUIC Opener для замера на сети (brodctl quic test): запись «режим[:cN][:lN][:tN]», например on_v2:c3:l600:t4.
//   cN — число приманок (decoy_count), lN — длина приманки v2 (decoy_length), tN — TTL (decoy_ttl).

import (
	"fmt"
	"strconv"
	"strings"
)

// String — каноническая запись варианта (она же подпись в таблице замера); у off и нулевых полей суффиксов нет.
func (o OpenerOptions) String() string {
	s := o.Mode
	if s == "" {
		s = OpenerOff
	}
	if o.Mode == OpenerOff || o.Mode == "" {
		return s
	}
	if o.Count > 0 {
		s += ":c" + strconv.Itoa(o.Count)
	}
	if o.Length > 0 && o.HasLength() {
		s += ":l" + strconv.Itoa(o.Length)
	}
	if o.TTL > 0 {
		s += ":t" + strconv.Itoa(o.TTL)
	}
	return s
}

// ParseOpenerVariant разбирает запись варианта и проверяет пределы; ошибка говорит, что не так.
func ParseOpenerVariant(spec string) (OpenerOptions, error) {
	if strings.TrimSpace(spec) == "" {
		return OpenerOptions{}, fmt.Errorf("пустой вариант")
	}
	parts := strings.Split(strings.TrimSpace(spec), ":")
	mode, ok := NormalizeOpener(parts[0])
	if !ok {
		return OpenerOptions{}, fmt.Errorf("режим %q: допустимо off | auto | on | auto_v2 | on_v2 | auto_init | on_init", parts[0])
	}
	o := OpenerOptions{Mode: mode}
	if mode == OpenerOff && len(parts) > 1 {
		return o, fmt.Errorf("%q: у off нет параметров приманки", spec)
	}
	for _, p := range parts[1:] {
		if len(p) < 2 {
			return o, fmt.Errorf("%q: пустой параметр", spec)
		}
		n, err := strconv.Atoi(p[1:])
		if err != nil {
			return o, fmt.Errorf("%q: параметр %q не число", spec, p)
		}
		switch p[0] {
		case 'c':
			if n < 1 || n > OpenerMaxCount {
				return o, fmt.Errorf("%q: число приманок c%d вне 1..%d", spec, n, OpenerMaxCount)
			}
			o.Count = n
		case 'l':
			if !o.HasLength() {
				return o, fmt.Errorf("%q: длина (l) задаётся только у auto_v2, on_v2, auto_init и on_init", spec)
			}
			lo := OpenerMinLen
			if o.initial() {
				lo = OpenerMinInit
			}
			if n < lo || n > OpenerMaxLen {
				return o, fmt.Errorf("%q: длина l%d вне %d..%d", spec, n, lo, OpenerMaxLen)
			}
			o.Length = n
		case 't':
			if n < 1 || n > 255 {
				return o, fmt.Errorf("%q: TTL t%d вне 1..255", spec, n)
			}
			o.TTL = n
		default:
			return o, fmt.Errorf("%q: неизвестный параметр %q (c, l, t)", spec, p)
		}
	}
	return o, nil
}

// ParseOpenerVariants разбирает список через запятую; повторы убираются, порядок сохраняется. Пустая строка — набор по умолчанию.
func ParseOpenerVariants(list string) ([]OpenerOptions, error) {
	if strings.TrimSpace(list) == "" {
		return DefaultOpenerVariants(), nil
	}
	var out []OpenerOptions
	seen := map[OpenerOptions]bool{}
	for _, s := range strings.Split(list, ",") {
		if strings.TrimSpace(s) == "" {
			continue
		}
		o, err := ParseOpenerVariant(s)
		if err != nil {
			return nil, err
		}
		if !seen[o] {
			seen[o] = true
			out = append(out, o)
		}
	}
	if len(out) == 0 {
		return DefaultOpenerVariants(), nil
	}
	return out, nil
}

// DefaultOpenerVariants — набор замера по умолчанию, от простого к сложному (при равном результате побеждает более ранний). Всё выразимо
// движком с патчами 0014 и 0015. Режимы auto и auto_v2 не входят: у них рукопожатие сначала идёт чистым, их итог — это итог on/on_v2 плюс
// лишний круг; задать их можно через -modes.
//   - on: приманка в один нулевой байт (нет фиксированного бита, QUIC-сервер отбрасывает);
//   - on_v2: датаграмма 1200 байт с версией QUIC v2 (draft-фильтр v1 её не узнаёт);
//   - c2, c3: несколько приманок («первые три датаграммы» из kelmenhorst/evade.md);
//   - l1000, l600: приманка v2 короче порога 1000 байт, о котором пишут для фильтра ТСПУ (проходит, если режется только крупное);
//   - t4: TTL истекает по дороге: приманку видит наблюдатель, сервер нет;
//   - on_init: настоящий Initial QUIC v1 с безобидным именем в ClientHello (патч 0018): DPI, расшифровывающий Initial, читает чужое имя.
func DefaultOpenerVariants() []OpenerOptions {
	return []OpenerOptions{
		{Mode: OpenerOff},
		{Mode: OpenerOn},
		{Mode: OpenerOnV2},
		{Mode: OpenerOnV2, Count: 2},
		{Mode: OpenerOnV2, Count: 3},
		{Mode: OpenerOnV2, Length: 1000},
		{Mode: OpenerOnV2, Length: 600},
		{Mode: OpenerOnV2, TTL: 4},
		{Mode: OpenerOn, Count: 3},
		{Mode: OpenerOn, TTL: 4},
		{Mode: OpenerOnInit},
		{Mode: OpenerOnInit, Count: 2},
		{Mode: OpenerOnInit, TTL: 4},
	}
}

// OpenerTestConfig — конфиг временного движка для одного замера: base (маршрут и DNS, как у боевого движка) плюс блок lx варианта.
func OpenerTestConfig(base map[string]any, o OpenerOptions) map[string]any {
	cfg := map[string]any{}
	for k, v := range base {
		cfg[k] = v
	}
	if blk := OpenerLXBlockOpts(o); blk != nil {
		cfg["lx"] = blk
	}
	return cfg
}
