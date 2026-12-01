package cli_test

import (
	"strings"
	"testing"
)

func TestTrafficApps(t *testing.T) {
	e := setup(t)
	if out := e.must(t, "traffic-apps"); !strings.Contains(out, "выключен") || !strings.Contains(out, "нет данных") {
		t.Fatalf("по умолчанию: %s", out)
	}
	if out := e.must(t, "traffic-apps", "on"); !strings.Contains(out, "включён") {
		t.Fatalf("on: %s", out)
	}
	if out := e.must(t, "traffic-apps", "--days", "3"); strings.Contains(out, "выключен") || !strings.Contains(out, "за 3 дн.") {
		t.Fatalf("после включения: %s", out)
	}
	e.must(t, "traffic-apps", "clear")
	e.must(t, "traffic-apps", "off")
	if code, _, _ := e.run("traffic-apps", "bogus"); code != 2 {
		t.Fatalf("неверная подкоманда: код %d", code)
	}
}
