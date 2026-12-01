package cli

import (
	"fmt"
	"strings"
)

var serviceStatusText = map[string]string{
	"available":   "доступен",
	"limited":     "ограничен",
	"unavailable": "недоступен",
	"unknown":     "не удалось проверить",
}

var ipKindText = map[string]string{
	"datacenter":  "дата-центр",
	"residential": "домашний/провайдерский",
	"mobile":      "мобильный",
	"business":    "организация",
	"unknown":     "не определён",
}

// serviceCheck: проверка сервисов через активный выход. Код возврата 0 всегда, если проверка состоялась: статусы — информация, не ошибка.
func (a *app) serviceCheck(args []string) error {
	if len(args) != 0 {
		return errUsage
	}
	var r map[string]any
	if err := a.call("POST", "/v1/service-check", nil, &r); err != nil {
		return err
	}
	if a.show(r) {
		return nil
	}
	fmt.Fprint(a.env.Out, serviceReportText(r))
	return nil
}

// serviceReportText — понятный вывод проверки сервисов: выход, тип адреса, по строке на сервис, оговорка.
func serviceReportText(r map[string]any) string {
	var b strings.Builder
	ip, country := str(r, "ip"), str(r, "country")
	if ip != "" || country != "" {
		fmt.Fprintf(&b, "выход: %s %s\n", ip, country)
	}
	if t, ok := r["ip_type"].(map[string]any); ok {
		kind := str(t, "kind")
		text := ipKindText[kind]
		if text == "" {
			text = kind
		}
		line := "тип адреса: " + text
		if fl, _ := t["flags"].([]any); len(fl) > 0 {
			parts := make([]string, 0, len(fl))
			for _, f := range fl {
				parts = append(parts, fmt.Sprint(f))
			}
			line += " (помечен как: " + strings.Join(parts, ", ") + ")"
		}
		if d := str(t, "detail"); d != "" {
			line += "; " + d
		}
		b.WriteString(line + "\n")
	}
	svcs, _ := r["services"].([]any)
	for _, s := range svcs {
		m, _ := s.(map[string]any)
		st := serviceStatusText[str(m, "status")]
		if st == "" {
			st = str(m, "status")
		}
		line := fmt.Sprintf("  %-16s %s", str(m, "name"), st)
		if reg := str(m, "region"); reg != "" {
			line += " [" + reg + "]"
		}
		if d := str(m, "detail"); d != "" {
			line += ": " + d
		}
		b.WriteString(line + "\n")
	}
	if n := str(r, "note"); n != "" {
		b.WriteString("\n" + n + "\n")
	}
	return b.String()
}
