package paths

import (
	"regexp"
	"strings"
	"unicode/utf16"
)

// Хорошо известные SID: SYSTEM и встроенная группа «Администраторы».
const (
	sidSystem = "S-1-5-18"
	sidAdmins = "S-1-5-32-544"
)

// principals возвращает SID, которым оставляется полный доступ: SYSTEM, администраторы и (если процесс работает не от них) учётная запись процесса.
func principals(currentSID string) []string {
	out := []string{sidSystem, sidAdmins}
	if s := strings.TrimSpace(currentSID); s != "" && s != sidSystem && s != sidAdmins {
		out = append(out, s)
	}
	return out
}

// PrivateFileResetArgs — первый шаг закрытия файла: `icacls <файл> /reset` убирает ВСЕ явные записи (в том числе чужие SID, которые
// `/grant:r` не трогает) и возвращает наследование. Сразу за ним выполняется PrivateFileArgs. Два вызова, а не один: порядок обработки
// ключей внутри одного вызова icacls мы не проверяли на Windows и на него не полагаемся.
func PrivateFileResetArgs(path string) []string { return []string{path, "/reset"} }

// PrivateFileArgs собирает аргументы icacls, которые закрывают файл для всех, кроме SYSTEM, администраторов и (если процесс работает не
// от SYSTEM) учётной записи процесса. Наследование от каталога отключается: иначе в %ProgramData% файл остаётся читаемым для «Users».
// SID передаются со звёздочкой, чтобы не зависеть от языка системы. Чистая функция: проверяется тестами на любой ОС.
func PrivateFileArgs(path, currentSID string) []string {
	args := []string{path, "/inheritance:r", "/grant:r"}
	for _, s := range principals(currentSID) {
		args = append(args, "*"+s+":F")
	}
	return args
}

// PrivateDirArgs — то же для каталога состояния, но права наследуются новыми файлами и подкаталогами ((OI)(CI)): WAL/SHM SQLite, журналы,
// lock и всё, что появится после старта, получают закрытый ACL сразу. Явные записи каталога не сбрасываются (`/reset` здесь нельзя):
// установщик выдал пользователю приложения чтение самого каталога без наследования (чтобы видеть killswitch.active), это сохраняется.
// Подкаталог run с собственным защищённым ACL (сокет и api-access.json для пользователя) от изменения родителя не страдает.
func PrivateDirArgs(path, currentSID string) []string {
	args := []string{path, "/inheritance:r", "/grant:r"}
	for _, s := range principals(currentSID) {
		args = append(args, "*"+s+":(OI)(CI)F")
	}
	return args
}

// SkipHarden — файлы каталога состояния, которые приложению (обычному пользователю) нужно читать напрямую: признак киллсвитча.
func SkipHarden(name string) bool { return strings.EqualFold(name, "killswitch.active") }

// ---- снятие лишних наследуемых записей каталога ----
//
// После запуска zip-демона с повышением прав на каталоге остаётся явная запись `<пользователь>:(OI)(CI)(F)`, и /grant:r в HardenDir её не
// трогает (он перезаписывает только свои три SID). Новые WAL/SHM наследовали бы доступ пользователя. Разбираем не текстовый вывод icacls
// (он локализован: «СИСТЕМА», «Администраторы»), а SDDL из `icacls <каталог> /save <файл>`: там SID и флаги записей не зависят от языка.
// Любая неоднозначность — ничего не удаляется.

// Ace — разобранная запись DACL в SDDL: (тип;флаги;права;;;SID).
type Ace struct {
	Type, Flags, Rights, SID string
}

// Inheritable — запись наследуется потомками (флаги OI или CI).
func (a Ace) Inheritable() bool { return hasFlag(a.Flags, "OI") || hasFlag(a.Flags, "CI") }

func hasFlag(flags, f string) bool {
	for i := 0; i+2 <= len(flags); i += 2 {
		if flags[i:i+2] == f {
			return true
		}
	}
	return false
}

// DecodeSave превращает содержимое файла `icacls /save` в текст: файл обычно UTF-16LE с BOM, на всякий случай понимаем и UTF-8/ANSI.
func DecodeSave(b []byte) string {
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		return decodeUTF16LE(b[2:])
	}
	// Windows 11 22000 пишет `icacls /save` в UTF-16LE БЕЗ BOM (приёмка Windows №13: разбор «DACL не разобран», потому что текст оставался с нулевыми
	// байтами). Признак: чётная длина и нулевые байты на нечётных позициях ASCII-текста.
	if looksUTF16LE(b) {
		return decodeUTF16LE(b)
	}
	return strings.TrimPrefix(string(b), "\ufeff")
}

func decodeUTF16LE(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
	}
	return string(utf16.Decode(u))
}

// looksUTF16LE: у ASCII-текста в UTF-16LE каждый второй байт нулевой; в обычном тексте (UTF-8, ANSI) нулевых байтов нет.
func looksUTF16LE(b []byte) bool {
	if len(b) < 4 || len(b)%2 != 0 {
		return false
	}
	zeros, pairs := 0, len(b)/2
	for i := 1; i < len(b); i += 2 {
		if b[i] == 0 {
			zeros++
		}
	}
	return zeros*10 >= pairs*7
}

var daclStart = regexp.MustCompile(`D:[PAIR]*\(`)

// sddlAliases — псевдонимы SID из SDDL, которые нам встречаются; остальные считаем неизвестными (запись не трогаем).
var sddlAliases = map[string]string{
	"SY": sidSystem, "BA": sidAdmins, "CO": "S-1-3-0", "OW": "S-1-3-4",
	"BU": "S-1-5-32-545", "BG": "S-1-5-32-546", "WD": "S-1-1-0", "AU": "S-1-5-11", "IU": "S-1-5-4",
}

// ParseDACL разбирает DACL из текста сохранения icacls. ok=false — формат не распознан или скобки не сходятся: вызывающий ничего не меняет.
// Записи с вложенными скобками (условные ACE) и с неизвестными псевдонимами SID пропускаются с SID="?": они не попадут в удаление.
func ParseDACL(text string) (aces []Ace, ok bool) {
	loc := daclStart.FindStringIndex(text)
	if loc == nil {
		return nil, false
	}
	rest := text[loc[1]-1:]
	depth, start := 0, -1
	for i, r := range rest {
		switch r {
		case '(':
			if depth == 0 {
				start = i + 1
			}
			depth++
		case ')':
			depth--
			if depth < 0 {
				return nil, false
			}
			if depth == 0 {
				aces = append(aces, parseAce(rest[start:i]))
			}
		default:
			if depth == 0 && (r == 'S' || r == '\r' || r == '\n') { // «S:» — начало SACL, конец DACL; перевод строки — конец данных
				return aces, true
			}
		}
	}
	return aces, depth == 0
}

func parseAce(s string) Ace {
	f := strings.Split(strings.TrimSpace(s), ";")
	if strings.ContainsAny(s, "()") || len(f) != 6 {
		return Ace{SID: "?"}
	}
	sid := strings.ToUpper(strings.TrimSpace(f[5]))
	if a, ok := sddlAliases[sid]; ok {
		sid = a
	} else if !strings.HasPrefix(sid, "S-1-") {
		sid = "?"
	}
	return Ace{Type: f[0], Flags: strings.ToUpper(f[1]), Rights: f[2], SID: sid}
}

// removable — принципалы, чьи наследуемые права на каталоге состояния считаются лишними: учётные записи и группы машины или домена и
// широкие встроенные группы. Всё прочее (службы NT SERVICE, пакеты приложений, неизвестное) не трогаем.
func removable(sid string) bool {
	switch sid {
	case "S-1-5-32-545", "S-1-5-32-546", "S-1-1-0", "S-1-5-11", "S-1-5-4":
		return true
	}
	return strings.HasPrefix(sid, "S-1-5-21-")
}

// readExecMask — права RX, которые install.ps1 выдаёт пользователю приложения на сам каталог.
const readExecMask = 0x1200a9

// isReadExec: права записи — подмножество чтения и выполнения (шестнадцатеричная маска либо FR/GR/GX).
func isReadExec(rights string) bool {
	if strings.HasPrefix(strings.ToLower(rights), "0x") {
		var m uint64
		for _, c := range strings.ToLower(rights[2:]) {
			d := strings.IndexRune("0123456789abcdef", c)
			if d < 0 {
				return false
			}
			m = m<<4 | uint64(d)
		}
		return m&^readExecMask == 0
	}
	if rights == "" || len(rights)%2 != 0 {
		return false
	}
	for i := 0; i < len(rights); i += 2 {
		switch rights[i : i+2] {
		case "FR", "GR", "GX":
		default:
			return false
		}
	}
	return true
}

// StaleGrants решает, что снять: SID с наследуемой разрешающей записью (OI/CI), которых нет в белом списке (SYSTEM, администраторы,
// CREATOR OWNER, OWNER RIGHTS, SID процесса). remove — SID для `/remove:g`; restoreRX — те из них, у кого была и ненаследуемая запись только
// на чтение (RX выдан установщиком): /remove:g сносит все разрешения SID, поэтому RX без наследования выдаётся заново. Если у SID есть другая
// ненаследуемая запись (не RX) или запись не разобрана, SID не трогаем: неоднозначность — ничего не удалять.
func StaleGrants(aces []Ace, currentSID string) (remove, restoreRX []string) {
	keep := map[string]bool{sidSystem: true, sidAdmins: true, "S-1-3-0": true, "S-1-3-4": true}
	if s := strings.ToUpper(strings.TrimSpace(currentSID)); s != "" {
		keep[s] = true
	}
	type info struct{ inh, rx, other bool }
	by := map[string]*info{}
	var order []string
	for _, a := range aces {
		if a.SID == "?" || a.Type != "A" || !removable(a.SID) || keep[a.SID] {
			continue
		}
		if hasFlag(a.Flags, "ID") { // унаследованная от родителя запись снимается не здесь
			continue
		}
		in := by[a.SID]
		if in == nil {
			in = &info{}
			by[a.SID] = in
			order = append(order, a.SID)
		}
		switch {
		case a.Inheritable():
			in.inh = true
		case isReadExec(a.Rights):
			in.rx = true
		default:
			in.other = true
		}
	}
	for _, sid := range order {
		in := by[sid]
		if !in.inh || in.other {
			continue
		}
		remove = append(remove, sid)
		if in.rx {
			restoreRX = append(restoreRX, sid)
		}
	}
	return remove, restoreRX
}
