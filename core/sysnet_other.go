//go:build !windows

package core

import (
	"bufio"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// osAdapters вне Windows: имена и состояние из net.Interfaces, шлюзы по умолчанию из /proc/net/route (Linux). DNS системы здесь даёт
// SystemDNS (resolv.conf), поэтому поле DNS пустое.
func osAdapters() []netAdapter {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	gws := linuxDefaultGateways()
	var out []netAdapter
	for _, i := range ifs {
		out = append(out, netAdapter{
			Name:     i.Name,
			Up:       i.Flags&net.FlagUp != 0 && i.Flags&net.FlagRunning != 0,
			Loopback: i.Flags&net.FlagLoopback != 0,
			Gateways: gws[i.Name],
		})
	}
	return out
}

// linuxDefaultGateways: интерфейс → шлюзы маршрутов по умолчанию IPv4 (/proc/net/route, адрес в little-endian hex).
func linuxDefaultGateways() map[string][]net.IP {
	out := map[string][]net.IP{}
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Scan() // заголовок
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 4 || fs[1] != "00000000" {
			continue
		}
		flags, _ := strconv.ParseUint(fs[3], 16, 32)
		g, err := strconv.ParseUint(fs[2], 16, 32)
		if err != nil || flags&0x2 == 0 || g == 0 { // RTF_GATEWAY
			continue
		}
		ip := make(net.IP, 4)
		binary.LittleEndian.PutUint32(ip, uint32(g))
		out[fs[0]] = append(out[fs[0]], ip)
	}
	return out
}

// osProcesses: имена процессов из /proc/*/comm (Linux; на других системах и на Android список пуст).
func osProcesses() []string {
	ents, err := filepath.Glob("/proc/[0-9]*/comm")
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range ents {
		if b, err := os.ReadFile(p); err == nil {
			out = append(out, strings.TrimSpace(string(b)))
		}
	}
	return out
}
