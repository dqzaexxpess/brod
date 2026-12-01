// Команда warp: регистрация устройства в Cloudflare WARP и проверка самого WARP теми же уровнями L2–L4.
//
//	warp register [-masque] [-out work/warp/account.json]   # внешнее действие: запросы к api.cloudflareclient.com; -masque: блок masque в тот же файл
//	warp test [-account f] [-mask none|quic|dns|stun|sip] [-endpoint host] [-port N] [-mtu N] [-jc N -jmin N -jmax N]
//
// Секреты пишутся только в файл -out (права 0600); в stdout их нет.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"brod/engine"
	"brod/prober"
	"brod/warp"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: warp register|test [flags]")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "register":
		register(os.Args[2:])
	case "test":
		test(os.Args[2:])
	default:
		fmt.Fprintln(os.Stderr, "неизвестная команда", os.Args[1])
		os.Exit(2)
	}
}

func register(args []string) {
	fs := flag.NewFlagSet("register", flag.ExitOnError)
	out := fs.String("out", "work/warp/account.json", "куда сохранить аккаунт (секреты, права 0600)")
	force := fs.Bool("force", false, "перезаписать существующий аккаунт")
	masque := fs.Bool("masque", false, "завести MASQUE-устройство и дописать блок masque в файл (WireGuard-поля существующего аккаунта не трогаются)")
	fs.Parse(args)
	if *masque {
		registerMasque(*out, *force)
		return
	}
	if _, err := os.Stat(*out); err == nil && !*force {
		fmt.Fprintf(os.Stderr, "%s уже существует (аккаунт не перерегистрируется; -force чтобы заменить)\n", *out)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	acc, err := warp.Register(ctx, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ошибка:", err)
		os.Exit(1)
	}
	_ = os.MkdirAll(filepath.Dir(*out), 0o700)
	b, _ := json.MarshalIndent(acc, "", " ")
	if err := os.WriteFile(*out, b, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("зарегистрировано; аккаунт сохранён в %s (0600). Внутренний адрес %s, пир %s…, reserved=%v\n", *out, acc.AddrV4, acc.PeerPublicKey[:6], acc.Reserved())
}

// registerMasque заводит MASQUE-устройство и пишет его блоком masque (как core.RegisterWarpMasque): прежний WireGuard-аккаунт цел.
func registerMasque(out string, force bool) {
	var acc warp.Account
	if b, err := os.ReadFile(out); err == nil {
		if err := json.Unmarshal(b, &acc); err != nil {
			fmt.Fprintf(os.Stderr, "%s не разобран: %v\n", out, err)
			os.Exit(1)
		}
		if acc.HasMasque() && !force {
			fmt.Fprintf(os.Stderr, "в %s MASQUE-устройство уже есть (-force чтобы заменить)\n", out)
			os.Exit(1)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	m, err := warp.RegisterMasqueHosts(ctx, nil, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ошибка:", err)
		os.Exit(1)
	}
	if err := m.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "ответ регистрации MASQUE не годится:", err)
		os.Exit(1)
	}
	acc.Masque = m
	_ = os.MkdirAll(filepath.Dir(out), 0o700)
	b, _ := json.MarshalIndent(&acc, "", " ")
	if err := os.WriteFile(out, b, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("MASQUE зарегистрирован; блок masque сохранён в %s (0600). Адрес клиента %s, эндпоинт %s:%d\n", out, m.AddrV4, m.Host, m.Port)
}

func test(args []string) {
	fs := flag.NewFlagSet("test", flag.ExitOnError)
	accFile := fs.String("account", "work/warp/account.json", "файл аккаунта")
	mask := fs.String("mask", "none", "none (обычный WG) | quic | dns | stun | sip (AWG)")
	endpoint := fs.String("endpoint", "", "host пира (по умолчанию engage.cloudflareclient.com)")
	port := fs.Uint("port", 0, "порт пира (по умолчанию 2408)")
	mtu := fs.Uint("mtu", 0, "MTU (по умолчанию 1280)")
	jc := fs.Uint("jc", 0, "AWG Jc")
	jmin := fs.Uint("jmin", 0, "AWG Jmin")
	jmax := fs.Uint("jmax", 0, "AWG Jmax")
	wait := fs.Duration("timeout", 25*time.Second, "общий таймаут проверки")
	masque := fs.Bool("masque", false, "проверять MASQUE-устройство (outbound masque) вместо WireGuard; -endpoint/-port/-mtu относятся к нему")
	sni := fs.String("sni", "", "SNI MASQUE (по умолчанию как у движка)")
	vhttp := fs.String("vhttp", "", "MASQUE: auto | h3 | h2 (по умолчанию auto)")
	awg := fs.String("awg", "", "свой профиль AmneziaWG вместо маски: jc=4,jmin=40,jmax=70,s1=0,... (как «Ручные параметры» в приложении)")
	hold := fs.Duration("hold", 0, "держать туннель и повторять L2 каждые -every до этого срока (воспроизведение «первая проверка проходит, потом тишина»)")
	every := fs.Duration("every", 5*time.Second, "период повторных L2 при -hold")
	l2only := fs.Bool("l2-only", false, "только L2; код возврата 0 = WARP работает, 1 = нет (для скриптов сканирования)")
	fs.Parse(args)

	b, err := os.ReadFile(*accFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "аккаунт:", err)
		os.Exit(1)
	}
	var acc warp.Account
	if err := json.Unmarshal(b, &acc); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *awg != "" {
		acc.AWG = map[string]string{}
		for _, kv := range strings.Split(*awg, ",") {
			k, v, ok := strings.Cut(strings.TrimSpace(kv), "=")
			if !ok {
				fmt.Fprintln(os.Stderr, "-awg: ожидается ключ=значение:", kv)
				os.Exit(2)
			}
			acc.AWG[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}
	m := *mask
	if m == "none" {
		m = ""
	}
	var cfg []byte
	if *masque {
		if !acc.HasMasque() {
			fmt.Fprintln(os.Stderr, "в аккаунте нет MASQUE-устройства (warp register -masque)")
			os.Exit(1)
		}
		ob := acc.MasqueOutbound(warp.MasqueOptions{Tag: "warp", Host: *endpoint, Port: uint16(*port), MTU: uint32(*mtu), VHTTP: *vhttp, SNI: *sni})
		cfg, _ = json.Marshal(map[string]any{"outbounds": []any{ob}})
	} else {
		ep := acc.Endpoint(warp.Options{Mask: m, Endpoint: *endpoint, Port: uint16(*port), MTU: uint32(*mtu), Jc: uint32(*jc), Jmin: uint32(*jmin), Jmax: uint32(*jmax)})
		cfg, _ = json.Marshal(map[string]any{"endpoints": []any{ep}})
	}

	eng, err := engine.NewFromJSON("error", cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "движок не принял конфиг WARP:", err)
		os.Exit(1)
	}
	defer eng.Close()
	p, err := eng.Existing("warp")
	if err != nil {
		fmt.Fprintln(os.Stderr, "outbound через WARP:", err)
		os.Exit(1)
	}
	defer p.Close()

	// первое рукопожатие WG/AWG к WARP то мгновенное, то с повтором через 5 с (таймер WireGuard) — даём L2 почти весь общий таймаут
	prober.L2Timeout = *wait - 2*time.Second
	if prober.L2Timeout < 10*time.Second {
		prober.L2Timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), *wait)
	defer cancel()
	fmt.Printf("WARP (%s endpoint=%s:%v mtu=%v):\n", warpHeaderMode(*mask, *awg), orDef(*endpoint, "engage.cloudflareclient.com"), orDefU(*port, 2408), orDefU(*mtu, 1280))
	if *hold > 0 {
		t0 := time.Now()
		fails := 0
		for time.Since(t0) < *hold {
			cctx, ccancel := context.WithTimeout(context.Background(), *wait)
			r := prober.L2(cctx, p)
			ccancel()
			fmt.Printf("t=%4.0fс L2 %v %d мс %s\n", time.Since(t0).Seconds(), r.OK, r.LatencyMs, r.Class)
			if !r.OK {
				fails++
			}
			time.Sleep(*every)
		}
		if fails > 0 {
			os.Exit(1)
		}
		return
	}
	if *l2only {
		r := prober.L2(ctx, p)
		fmt.Printf("L2 %v %d мс %s\n", r.OK, r.LatencyMs, r.Class)
		if !r.OK {
			os.Exit(1)
		}
		return
	}
	var wg sync.WaitGroup
	res := make([]prober.Result, 5)
	run := func(i int, f func() prober.Result) { wg.Add(1); go func() { defer wg.Done(); res[i] = f() }() }
	run(0, func() prober.Result { return prober.L2(ctx, p) })
	run(1, func() prober.Result { return prober.L3(ctx, p, 256*1024) })
	run(2, func() prober.Result { return prober.L4YouTube(ctx, p) })
	run(3, func() prober.Result { return prober.L4Telegram(ctx, p) })
	run(4, func() prober.Result { return prober.L4GoogleAPI(ctx, p) })
	wg.Wait()
	for _, r := range res {
		st := "ОК "
		if !r.OK {
			st = "нет"
		}
		fmt.Printf("  L%d %-18s %s  %5d мс  %s %s\n", r.Level, r.Target, st, r.LatencyMs, r.Class, r.Detail)
	}
}

func orDef(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
func orDefU(v, d uint) uint {
	if v == 0 {
		return d
	}
	return v
}

var _ = filepath.Join

// warpHeaderMode — как в заголовке называется режим маскировки: при -awg маска не используется, действует свой профиль AmneziaWG.
func warpHeaderMode(mask, awg string) string {
	if awg != "" {
		return "свой профиль AWG"
	}
	return "mask=" + mask
}
