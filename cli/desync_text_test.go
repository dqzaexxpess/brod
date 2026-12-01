package cli

import (
	"strings"
	"testing"
)

func TestDesyncPickText(t *testing.T) {
	out := desyncPickText(map[string]any{
		"domains":  []any{"a.example.com", "b.example.com"},
		"baseline": map[string]any{"ok": 0.0, "total": 2.0, "domains": []any{map[string]any{"domain": "a.example.com", "ok": false, "error": "обрыв"}}},
		"results":  []any{map[string]any{"name": "split-sni", "title": "Разрез", "ok": 2.0, "total": 2.0, "avg_ms": 340.0}},
		"best":     map[string]any{"name": "split-sni"},
		"applied":  true, "rule_id": "r1", "note": "готово",
	})
	for _, want := range []string{"без обхода: 0 из 2", "a.example.com: обрыв", "1. split-sni", "2 из 2, в среднем 340 мс", "лучший: split-sni", "записан в правило r1", "готово"} {
		if !strings.Contains(out, want) {
			t.Fatalf("нет %q:\n%s", want, out)
		}
	}
}
