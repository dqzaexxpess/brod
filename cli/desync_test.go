package cli_test

import (
	"strings"
	"testing"
)

func TestDesyncCommandUsageAndErrors(t *testing.T) {
	e := setup(t)
	for _, args := range [][]string{{"desync"}, {"desync", "x"}, {"desync", "pick", "лишнее"}} {
		if code, _, _ := e.run(args...); code != 2 {
			t.Fatalf("%v: код %d, ожидался 2", args, code)
		}
	}
	// ошибка ввода приходит от демона как 400, в сеть тест не ходит
	if code, _, errs := e.run("desync", "pick", "-domain", "не домен"); code != 1 || !strings.Contains(errs, "400") {
		t.Fatalf("плохой домен: код %d, %q", code, errs)
	}
}
