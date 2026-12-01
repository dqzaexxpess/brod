package cli

import (
	"flag"
	"fmt"
	"io"
)

// trafficApps — статистика трафика по программам (API /v1/traffic/apps).
func (a *app) trafficApps(args []string) error {
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		switch args[0] {
		case "on", "off":
			var r map[string]any
			if err := a.call("PUT", "/v1/traffic/apps", map[string]any{"enabled": args[0] == "on"}, &r); err != nil {
				return err
			}
			if a.show(r) {
				return nil
			}
			if args[0] == "on" {
				fmt.Fprintln(a.env.Out, "учёт по программам включён (имя процесса появится у новых соединений; на Linux VPN при этом перезапущен)")
			} else {
				fmt.Fprintln(a.env.Out, "учёт по программам выключен (накопленное осталось: `traffic-apps clear` стирает)")
			}
			if e := str(r, "reload_error"); e != "" {
				fmt.Fprintln(a.env.Out, "перезапуск VPN не удался:", e)
			}
			return nil
		case "clear":
			if err := a.call("DELETE", "/v1/traffic/apps", nil, nil); err != nil {
				return err
			}
			if !a.asJSON {
				fmt.Fprintln(a.env.Out, "статистика по программам стёрта")
			}
			return nil
		}
		return errUsage
	}
	fs := flag.NewFlagSet("traffic-apps", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	days := fs.Int("days", 7, "период, дней")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return errUsage
	}
	var r map[string]any
	if err := a.call("GET", fmt.Sprintf("/v1/traffic/apps?days=%d", *days), nil, &r); err != nil {
		return err
	}
	if a.show(r) {
		return nil
	}
	if r["enabled"] != true {
		fmt.Fprintln(a.env.Out, "учёт по программам выключен: `brodctl traffic-apps on`")
	}
	print := func(title string, rows any) {
		list, _ := rows.([]any)
		fmt.Fprintf(a.env.Out, "%s:\n", title)
		if len(list) == 0 {
			fmt.Fprintln(a.env.Out, "  нет данных")
		}
		for _, x := range list {
			m, _ := x.(map[string]any)
			name := str(m, "app")
			if name == "" {
				name = "(не определено)"
			}
			fmt.Fprintf(a.env.Out, "  %-28s ↓ %-10s ↑ %s\n", name, humanBytes(num(m["down"])), humanBytes(num(m["up"])))
		}
	}
	print("сегодня", r["today"])
	print(fmt.Sprintf("за %d дн.", int(num(r["days"]))), r["range"])
	return nil
}
