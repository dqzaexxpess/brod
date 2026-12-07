package core

import (
	"fmt"
	"strconv"

	"brod/engine"
)

// SetQUICOpener — настройка «QUIC Opener (обход блокировки QUIC по первому пакету)»: off | auto | on, по умолчанию off. Меняется перезапуском
// ядра (как warp.*). Нужна не всем: только там, где сеть режет QUIC (hysteria2, tuic) по первому пакету рукопожатия.
//
// Механизм движка lx.sniff_guard, метод quic.decoy_first_byte: перед QUIC Initial в тот же сокет уходит один нулевой байт, сервер его отбрасывает.
//   - auto: прямой путь начинается «чистым»; после быстрого сбоя рукопожатия движок один раз повторяет его с приманкой, и если вышло — путь
//     запоминается подозрительным (до перезапуска ядра); наоборот тоже (приманка мешает — вернуться без неё).
//   - on: приманка перед каждым рукопожатием QUIC с первой попытки; если оно упало быстро, движок один раз пробует без неё (не чаще раза в 10 минут).
//
// Охват: узлы hysteria2 (без Salamander) и tuic; остальные, WARP и WireGuard — как раньше. Пробы узлов идут тем же вариантом, что боевые.
// Требует движка с патчем patches/lx/0013 (иначе настройка принимается, но не действует; об этом пишется в лог).
const SetQUICOpener = "quic.opener"

func quicOpenerSetting(v string) error {
	switch v {
	case engine.OpenerOff, engine.OpenerAuto, engine.OpenerOn, engine.OpenerAutoV2, engine.OpenerOnV2, engine.OpenerAutoInit, engine.OpenerOnInit:
		return nil
	}
	return fmt.Errorf("%w: допустимо off | auto | on | auto_v2 | on_v2 | auto_init | on_init", ErrInvalid)
}

// Форма приманки (патч движка 0015); всё необязательно, «0» или пусто — поведение по умолчанию. Меняются перезапуском ядра, как quic.opener.
// Подобрать значения можно замером на своей сети: brodctl quic test (quictest.go), он же применяет лучший вариант.
const (
	SetQUICOpenerCount = "quic.opener_count" // сколько приманок слать перед рукопожатием: 0 (одна) или 1..8
	SetQUICOpenerLen   = "quic.opener_len"   // длина приманки v2 в байтах: 0 (1200) или 32..1472; действует только в режимах auto_v2, on_v2, auto_init и on_init (у init не меньше 1200)
	SetQUICOpenerTTL   = "quic.opener_ttl"   // TTL приманок: 0 (обычный) или 1..255; малое значение истекает по дороге, сервер приманку не видит
)

func openerIntSetting(name string, lo, hi int, zeroOK bool) func(string) error {
	return func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || (n == 0 && !zeroOK) || (n != 0 && (n < lo || n > hi)) || n < 0 {
			return fmt.Errorf("%w: %s: 0 (по умолчанию) или число от %d до %d", ErrInvalid, name, lo, hi)
		}
		return nil
	}
}

var (
	quicOpenerCountSetting = openerIntSetting(SetQUICOpenerCount, 1, engine.OpenerMaxCount, true)
	quicOpenerLenSetting   = openerIntSetting(SetQUICOpenerLen, engine.OpenerMinLen, engine.OpenerMaxLen, true)
	quicOpenerTTLSetting   = openerIntSetting(SetQUICOpenerTTL, 1, 255, true)
)

// settingInt читает числовую настройку формы приманки; пусто и испорченное значение — 0 (по умолчанию).
func settingInt(v string) int {
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
