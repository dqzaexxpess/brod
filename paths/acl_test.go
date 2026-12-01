package paths

import (
	"reflect"
	"strings"
	"testing"
)

func TestPrivateFileArgs(t *testing.T) {
	base := []string{`C:\ProgramData\Brod\warp-account.json`, "/inheritance:r", "/grant:r", "*S-1-5-18:F", "*S-1-5-32-544:F"}
	for _, sid := range []string{"", "  ", "S-1-5-18", "S-1-5-32-544"} {
		if got := PrivateFileArgs(base[0], sid); !reflect.DeepEqual(got, base) {
			t.Fatalf("sid %q: %v", sid, got)
		}
	}
	got := PrivateFileArgs(base[0], "S-1-5-21-1-2-3-1001")
	want := append(append([]string{}, base...), "*S-1-5-21-1-2-3-1001:F")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("учётная запись процесса не добавлена: %v", got)
	}
	for _, a := range got {
		if a == "Users" || a == "*S-1-5-32-545:F" || a == "*S-1-1-0:F" {
			t.Fatalf("лишний доступ: %v", a)
		}
	}
}

func TestPrivateFileResetArgs(t *testing.T) {
	if got := PrivateFileResetArgs(`C:\x\f`); !reflect.DeepEqual(got, []string{`C:\x\f`, "/reset"}) {
		t.Fatal(got)
	}
}

func TestPrivateDirArgs(t *testing.T) {
	d := `C:\ProgramData\Brod`
	want := []string{d, "/inheritance:r", "/grant:r", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F"}
	if got := PrivateDirArgs(d, "S-1-5-18"); !reflect.DeepEqual(got, want) {
		t.Fatalf("SYSTEM: %v", got)
	}
	got := PrivateDirArgs(d, " S-1-5-21-1-2-3-1001 ")
	if !reflect.DeepEqual(got, append(want, "*S-1-5-21-1-2-3-1001:(OI)(CI)F")) {
		t.Fatalf("процесс: %v", got)
	}
	for _, a := range got {
		if a == "/reset" || strings.Contains(a, "S-1-5-32-545") || strings.Contains(a, "S-1-1-0") {
			t.Fatalf("недопустимый ключ: %v", a)
		}
	}
}

func TestSkipHarden(t *testing.T) {
	if !SkipHarden("killswitch.active") || !SkipHarden("KillSwitch.Active") || SkipHarden("warp-account.json") {
		t.Fatal("SkipHarden")
	}
}

// Вывод `icacls /save`: первая строка — имя, вторая — SDDL. Одинаков в любой локали (SID и флаги, не имена).
const (
	userSID  = "S-1-5-21-111-222-333-1001"
	otherSID = "S-1-5-21-111-222-333-1002"
	// после zip-демона от администратора: наследуемая запись пользователя и RX без наследования от установщика
	sddlStale = "brod\nD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + userSID + ")(A;;0x1200a9;;;" + userSID + ")\n"
	// как должно быть после установки
	sddlClean = "brod\nD:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;;0x1200a9;;;" + userSID + ")\n"
)

func TestParseDACL(t *testing.T) {
	aces, ok := ParseDACL(sddlStale)
	if !ok || len(aces) != 4 {
		t.Fatalf("ok=%v %v", ok, aces)
	}
	if aces[0].SID != sidSystem || aces[1].SID != sidAdmins || aces[2].SID != userSID || !aces[2].Inheritable() || aces[3].Inheritable() {
		t.Fatalf("%+v", aces)
	}
	// владелец и группа в начале, SACL в конце
	aces, ok = ParseDACL("O:BAG:SYD:PAI(A;OICI;FA;;;SY)(A;CIIO;FR;;;BU)S:AI(AU;SA;FA;;;WD)")
	if !ok || len(aces) != 2 || aces[1].SID != "S-1-5-32-545" || !aces[1].Inheritable() {
		t.Fatalf("ok=%v %+v", ok, aces)
	}
	for _, bad := range []string{"", "мусор", "D:PAI(A;OICI;FA;;;SY", "D:PAI)A;;(", "D:PAI(A;OICI;FA;;;SY))("} {
		if _, ok := ParseDACL(bad); ok {
			t.Fatalf("%q разобран", bad)
		}
	}
	// условная запись и неизвестный псевдоним не становятся кандидатами
	aces, _ = ParseDACL("D:(XA;OICI;FA;;;WD;(@User.x==1))(A;OICI;FA;;;LS)")
	for _, a := range aces {
		if a.SID != "?" {
			t.Fatalf("%+v", a)
		}
	}
}

func TestDecodeSave(t *testing.T) {
	var b = []byte{0xFF, 0xFE}
	for _, r := range "D:PAI(A;;FA;;;SY)\r\n" {
		b = append(b, byte(r), 0)
	}
	if got := DecodeSave(b); got != "D:PAI(A;;FA;;;SY)\r\n" {
		t.Fatalf("%q", got)
	}
	if got := DecodeSave([]byte("D:PAI(A;;FA;;;SY)")); got != "D:PAI(A;;FA;;;SY)" {
		t.Fatalf("%q", got)
	}
}

func TestStaleGrants(t *testing.T) {
	aces, _ := ParseDACL(sddlStale)
	rm, rx := StaleGrants(aces, sidSystem) // служба от SYSTEM
	if !reflect.DeepEqual(rm, []string{userSID}) || !reflect.DeepEqual(rx, []string{userSID}) {
		t.Fatalf("rm=%v rx=%v", rm, rx)
	}
	// штатный каталог: ничего не трогаем, RX без наследования остаётся
	aces, _ = ParseDACL(sddlClean)
	if rm, _ := StaleGrants(aces, sidSystem); len(rm) != 0 {
		t.Fatalf("штатная запись RX снята: %v", rm)
	}
	// запись процесса не снимается (zip-демон от этого пользователя)
	aces, _ = ParseDACL(sddlStale)
	if rm, _ := StaleGrants(aces, userSID); len(rm) != 0 {
		t.Fatalf("SID процесса снят: %v", rm)
	}
	// без RX: восстанавливать нечего
	aces, _ = ParseDACL("D:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + userSID + ")")
	if rm, rx := StaleGrants(aces, sidSystem); len(rm) != 1 || len(rx) != 0 {
		t.Fatalf("rm=%v rx=%v", rm, rx)
	}
	// Users/Everyone с наследованием снимаются; deny, унаследованные (ID), CREATOR OWNER, службы и неизвестное остаются
	aces, _ = ParseDACL("D:PAI(A;OICI;FA;;;SY)(A;OICIIO;FA;;;CO)(A;OICI;FA;;;BU)(A;CI;FR;;;WD)(D;OICI;FA;;;" + otherSID + ")" +
		"(A;OICIID;FA;;;S-1-5-11)(A;OICI;FA;;;S-1-5-80-1-2-3-4-5)(A;OICI;FA;;;LS)(A;OICI;FA;;;S-1-5-32-544)")
	rm, _ = StaleGrants(aces, "")
	if !reflect.DeepEqual(rm, []string{"S-1-5-32-545", "S-1-1-0"}) {
		t.Fatalf("%v", rm)
	}
	// у SID есть другая ненаследуемая запись, не RX: неоднозначно, не трогаем
	aces, _ = ParseDACL("D:PAI(A;OICI;FA;;;" + userSID + ")(A;;FA;;;" + userSID + ")")
	if rm, _ := StaleGrants(aces, sidSystem); len(rm) != 0 {
		t.Fatalf("неоднозначная запись снята: %v", rm)
	}
	// RX записанный символами
	aces, _ = ParseDACL("D:PAI(A;OICI;FA;;;" + userSID + ")(A;;GRGX;;;" + userSID + ")")
	if rm, rx := StaleGrants(aces, sidSystem); len(rm) != 1 || len(rx) != 1 {
		t.Fatalf("rm=%v rx=%v", rm, rx)
	}
}

func TestIsReadExec(t *testing.T) {
	for r, want := range map[string]bool{"0x1200a9": true, "0x120089": true, "0x1f01ff": false, "FA": false, "FR": true, "GRGX": true, "GRGW": false, "": false, "0xzz": false} {
		if isReadExec(r) != want {
			t.Fatalf("%q", r)
		}
	}
}

// Образец с Windows 11 22000 (приёмка №13): `icacls <каталог> /save` дал UTF-16LE без BOM, каталог называется «Brod», SDDL реальный.
func TestDecodeSaveUTF16NoBOM(t *testing.T) {
	text := "Brod\r\nD:PAI(A;;0x1200a9;;;S-1-5-21-1-2-3-1001)(A;OICI;FA;;;S-1-5-21-1-2-3-1001)(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)\r\n"
	var b []byte
	for _, r := range text {
		b = append(b, byte(r), byte(r>>8))
	}
	got := DecodeSave(b)
	if got != text {
		t.Fatalf("без BOM: %q", got)
	}
	aces, ok := ParseDACL(got)
	if !ok {
		t.Fatal("DACL из файла без BOM не разобран")
	}
	// у пользователя есть и ненаследуемая запись RX, и наследуемая FullControl: снимаем наследуемую, RX возвращаем
	stale, restore := StaleGrants(aces, "S-1-5-18")
	if !reflect.DeepEqual(stale, []string{"S-1-5-21-1-2-3-1001"}) || !reflect.DeepEqual(restore, []string{"S-1-5-21-1-2-3-1001"}) {
		t.Fatalf("к снятию: %v, вернуть RX: %v", stale, restore)
	}
	// русский текст в UTF-16LE (названия учёток в нелокализованном SDDL не встречаются, но кириллица в пути): тоже декодируется
	if got := DecodeSave([]byte{'D', 0, ':', 0, 0x3f, 0x04, 0, 0}); !strings.HasPrefix(got, "D:п") {
		t.Fatalf("кириллица: %q", got)
	}
	// обычный UTF-8 нулевыми байтами не считается
	if looksUTF16LE([]byte("D:PAI(A;;FA;;;SY)")) {
		t.Fatal("ASCII принят за UTF-16")
	}
}
