package cli

import (
	"errors"
	"flag"
	"fmt"
	"strings"
	"text/tabwriter"
)

// quicCmd: brodctl quic test | apply.
func (a *app) quicCmd(args []string) error {
	if len(args) == 0 {
		return errUsage
	}
	switch args[0] {
	case "test":
		return a.quicTest(args[1:])
	case "apply":
		if len(args) != 2 {
			return errUsage
		}
		return a.quicApply(args[1])
	}
	return errUsage
}

func (a *app) quicApply(variant string) error {
	var r map[string]any
	if err := a.call("POST", "/v1/quic/apply", map[string]any{"variant": variant}, &r); err != nil {
		return err
	}
	if a.show(r) {
		return nil
	}
	fmt.Fprintf(a.env.Out, "применено: %s; ядро перезапущено\n", settingsText(r["settings"]))
	return nil
}

// quicTest: замер вариантов приманки на этой сети. С -apply лучший вариант применяется (если он есть и отличается от текущего off).
func (a *app) quicTest(args []string) error {
	fs := flag.NewFlagSet("quic test", flag.ContinueOnError)
	fs.SetOutput(a.env.Err)
	node := fs.String("node", "", "узел (ID или префикс; hysteria2 без Salamander или tuic); по умолчанию подбираются сами")
	all := fs.Bool("all", false, "все подходящие узлы (до 8)")
	modes := fs.String("modes", "", "варианты через запятую: режим[:cN][:lN][:tN], режим — off|on|on_v2|on_init|auto|auto_v2|auto_init; c — число приманок, l — длина v2, t — TTL; по умолчанию набор из 10 вариантов")
	repeats := fs.Int("repeats", 0, "попыток на вариант и узел (по умолчанию 2, не больше 5)")
	timeout := fs.Int("timeout", 0, "предел одной попытки, секунд (по умолчанию 6, от 2 до 30)")
	nodes := fs.Int("nodes", 0, "сколько узлов брать при автовыборе (по умолчанию 2)")
	apply := fs.Bool("apply", false, "применить лучший вариант (записать quic.opener* и перезапустить ядро)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return errUsage
	}
	body := map[string]any{"node": *node, "all": *all, "repeats": *repeats, "timeout_ms": *timeout * 1000, "max_nodes": *nodes}
	if *modes != "" {
		body["modes"] = strings.Split(*modes, ",")
	}
	var rep map[string]any
	if !a.asJSON {
		fmt.Fprintln(a.env.Err, "замер идёт во временном движке, VPN не затрагивается; это занимает до нескольких минут...")
	}
	if err := a.call("POST", "/v1/quic/test", body, &rep); err != nil {
		return err
	}
	best := str(rep, "best")
	var applied map[string]any
	if *apply {
		switch {
		case best == "":
			// применять нечего: сказано в итоге ниже
		default:
			if err := a.call("POST", "/v1/quic/apply", map[string]any{"variant": best}, &applied); err != nil {
				return err
			}
		}
	}
	if a.asJSON {
		if applied != nil {
			rep["applied"] = applied
		}
		a.show(rep)
		return nil
	}
	fmt.Fprint(a.env.Out, quicReportText(rep))
	switch {
	case *apply && best == "":
		return errors.New("применять нечего: ни один вариант не прошёл")
	case *apply:
		fmt.Fprintf(a.env.Out, "\nприменено: %s; ядро перезапущено\n", settingsText(applied["settings"]))
	case best != "" && best != "off":
		fmt.Fprintf(a.env.Out, "\nПрименить: brodctl quic apply %s   (или повторить замер с -apply)\n", best)
	}
	return nil
}

func settingsText(v any) string {
	m, _ := v.(map[string]any)
	var parts []string
	for _, k := range []string{"quic.opener", "quic.opener_count", "quic.opener_len", "quic.opener_ttl"} {
		if s := str(m, k); s != "" {
			parts = append(parts, k+"="+s)
		}
	}
	return strings.Join(parts, " ")
}

var quicResultText = map[string]string{"works": "РАБОТАЕТ", "partial": "нестабильно", "fails": "не работает", "skipped": "не проверялся"}

// quicReportText — таблица замера: вариант, результат, время, попытки, узлы, причина отказа; затем итог и замечания.
func quicReportText(r map[string]any) string {
	var b strings.Builder
	nodes, _ := r["nodes"].([]any)
	fmt.Fprintf(&b, "Узлы замера (%d):\n", len(nodes))
	for _, n := range nodes {
		m, _ := n.(map[string]any)
		id := str(m, "id")
		if len(id) > 10 {
			id = id[:10]
		}
		fmt.Fprintf(&b, "  %s  %s  %s:%s\n", id, str(m, "proto"), str(m, "server"), str(m, "port"))
	}
	b.WriteString("\n")
	tw := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ВАРИАНТ\tРЕЗУЛЬТАТ\tВРЕМЯ\tПОПЫТКИ\tУЗЛЫ\tПРИЧИНА ОТКАЗА")
	rows, _ := r["rows"].([]any)
	for _, x := range rows {
		m, _ := x.(map[string]any)
		ms := "—"
		if v := str(m, "median_ms"); v != "" && v != "0" {
			ms = v + " мс"
		}
		res := quicResultText[str(m, "result")]
		if res == "" {
			res = str(m, "result")
		}
		tries := "—"
		if str(m, "tries") != "0" {
			tries = fmt.Sprintf("%s из %s", str(m, "ok"), str(m, "tries"))
		}
		nodesCol := "—"
		if str(m, "nodes") != "0" {
			nodesCol = fmt.Sprintf("%s из %s", str(m, "nodes_ok"), str(m, "nodes"))
		}
		why := ""
		if str(m, "result") != "works" {
			why = str(m, "class")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", str(m, "variant"), res, ms, tries, nodesCol, why)
	}
	_ = tw.Flush()
	fmt.Fprintf(&b, "\n%s\n", str(r, "verdict"))
	if notes, _ := r["notes"].([]any); len(notes) > 0 {
		for _, n := range notes {
			fmt.Fprintf(&b, "  - %v\n", n)
		}
	}
	return b.String()
}
