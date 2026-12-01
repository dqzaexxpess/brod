package cli

import (
	"strings"
	"testing"
)

func TestServiceReportText(t *testing.T) {
	out := serviceReportText(map[string]any{
		"ip": "203.0.113.9", "country": "DE", "note": "эвристика",
		"ip_type": map[string]any{"kind": "datacenter", "flags": []any{"vpn", "proxy"}},
		"services": []any{
			map[string]any{"name": "ChatGPT", "status": "available", "detail": "ok"},
			map[string]any{"name": "Netflix", "status": "limited", "region": "DE", "detail": "только оригиналы"},
			map[string]any{"name": "Gemini", "status": "unavailable"},
			map[string]any{"name": "YouTube Premium", "status": "unknown", "detail": "сеть"},
		}})
	for _, w := range []string{"выход: 203.0.113.9 DE", "тип адреса: дата-центр (помечен как: vpn, proxy)", "ChatGPT", "доступен", "Netflix", "ограничен [DE]: только оригиналы",
		"недоступен", "не удалось проверить: сеть", "эвристика"} {
		if !strings.Contains(out, w) {
			t.Errorf("нет %q:\n%s", w, out)
		}
	}
}
