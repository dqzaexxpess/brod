package cli

import (
	"flag"
	"fmt"
	"strings"
)

// desync: автоподбор профиля desync под сеть (core/desyncpick.go).
func (a *app) desync(args []string) error {
	if len(args) == 0 || args[0] != "pick" {
		return errUsage
	}
	fs := flag.NewFlagSet("desync pick", flag.ContinueOnError)
	fs.SetOutput(a.env.Err)
	var domains multi
	fs.Var(&domains, "domain", "тестовый домен (можно повторять или через запятую; по умолчанию настройка desync.probe_domains, иначе www.youtube.com, i.ytimg.com, discord.com)")
	top := fs.Int("top", 0, "сколько лучших наборов показать (по умолчанию 5)")
	apply := fs.Bool("apply", false, "записать победителя в правило шаблона «Обход DPI без VPN» (или создать правила) и перезапустить VPN")
	if pos := reorder(fs, args[1:]); len(pos) != 0 {
		return errUsage
	}
	body := map[string]any{"top": *top, "apply": *apply}
	if len(domains) > 0 {
		body["domains"] = []string(domains)
	}
	var r map[string]any
	if err := a.call("POST", "/v1/desync/pick", body, &r); err != nil {
		return err
	}
	if a.show(r) {
		return nil
	}
	pick, _ := r["pick"].(map[string]any)
	fmt.Fprint(a.env.Out, desyncPickText(pick))
	if e := str(r, "reload_error"); e != "" {
		fmt.Fprintf(a.env.Out, "VPN не перезапустился: %s\n", e)
	}
	return nil
}

// desyncPickText — понятный вывод подбора: контроль, лучшие наборы, вывод.
func desyncPickText(p map[string]any) string {
	var b strings.Builder
	item := func(m map[string]any) string {
		line := fmt.Sprintf("%v из %v", m["ok"], m["total"])
		if ms, _ := m["avg_ms"].(float64); ms > 0 {
			line += fmt.Sprintf(", в среднем %.0f мс", ms)
		}
		var bad []string
		ds, _ := m["domains"].([]any)
		for _, d := range ds {
			dm, _ := d.(map[string]any)
			if dm["ok"] != true {
				bad = append(bad, fmt.Sprintf("%s: %s", str(dm, "domain"), str(dm, "error")))
			}
		}
		if len(bad) > 0 {
			line += " (не открылось: " + strings.Join(bad, "; ") + ")"
		}
		return line
	}
	if doms, _ := p["domains"].([]any); len(doms) > 0 {
		var s []string
		for _, d := range doms {
			s = append(s, fmt.Sprint(d))
		}
		fmt.Fprintf(&b, "домены: %s\n", strings.Join(s, ", "))
	}
	if base, ok := p["baseline"].(map[string]any); ok {
		fmt.Fprintf(&b, "без обхода: %s\n", item(base))
	}
	res, _ := p["results"].([]any)
	for i, x := range res {
		m, _ := x.(map[string]any)
		fmt.Fprintf(&b, "%d. %-22s %s\n   %s\n", i+1, str(m, "name"), item(m), str(m, "title"))
	}
	if best, ok := p["best"].(map[string]any); ok {
		fmt.Fprintf(&b, "лучший: %s\n", str(best, "name"))
	}
	if p["applied"] == true {
		fmt.Fprintf(&b, "записан в правило %s, VPN перезапущен\n", str(p, "rule_id"))
	}
	if n := str(p, "note"); n != "" {
		fmt.Fprintln(&b, n)
	}
	return b.String()
}
