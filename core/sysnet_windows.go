package core

import (
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetIPForwardTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetIpForwardTable")

// mibIPForwardRow — MIB_IPFORWARDROW (iphlpapi, 56 байт).
type mibIPForwardRow struct {
	Dest, Mask, Policy, NextHop, IfIndex, Type, Proto, Age, NextHopAS uint32
	Metric1, Metric2, Metric3, Metric4, Metric5                       uint32
}

// defaultRouteMetrics возвращает для каждого интерфейса (по индексу) наименьшую метрику маршрута 0.0.0.0/0 из таблицы маршрутов IPv4.
// Ошибка или пустая таблица дают nil: тогда адаптеры упорядочиваются по шлюзам и метрикам интерфейсов.
func defaultRouteMetrics() map[uint32]uint32 {
	size := uint32(16 << 10)
	var buf []byte
	for i := 0; i < 4; i++ {
		buf = make([]byte, size)
		r, _, _ := procGetIPForwardTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0)
		if r == 0 {
			break
		}
		if syscall.Errno(r) != syscall.Errno(windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil
		}
		buf = nil
	}
	if len(buf) < 4 {
		return nil
	}
	n := uint64(*(*uint32)(unsafe.Pointer(&buf[0])))
	rowSize := uint64(unsafe.Sizeof(mibIPForwardRow{}))
	if 4+n*rowSize > uint64(len(buf)) {
		return nil
	}
	out := map[uint32]uint32{}
	for i := uint64(0); i < n; i++ {
		row := (*mibIPForwardRow)(unsafe.Pointer(&buf[4+i*rowSize]))
		if row.Dest != 0 || row.Mask != 0 {
			continue
		}
		if m, ok := out[row.IfIndex]; !ok || row.Metric1 < m {
			out[row.IfIndex] = row.Metric1
		}
	}
	return out
}

var procGetBestInterfaceEx = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetBestInterfaceEx")

// bestPublicInterfaces возвращает индексы интерфейсов, которые система выбирает для публичных адресов. Ошибка любого вызова даёт nil:
// решение откатывается к анализу маршрута по умолчанию.
func bestPublicInterfaces() map[uint32]bool {
	out := map[uint32]bool{}
	for _, ip := range [][4]byte{{1, 1, 1, 1}, {8, 8, 8, 8}, {9, 9, 9, 9}} {
		sa := windows.RawSockaddrInet4{Family: windows.AF_INET, Addr: ip}
		var idx uint32
		r, _, _ := procGetBestInterfaceEx.Call(uintptr(unsafe.Pointer(&sa)), uintptr(unsafe.Pointer(&idx)))
		if r != 0 || idx == 0 {
			return nil
		}
		out[idx] = true
	}
	return out
}

// ifTypePropVirtual — IF_TYPE_PROP_VIRTUAL (53): программные адаптеры (wintun, sing-tun).
const ifTypePropVirtual = 53

// osAdapters читает адаптеры через GetAdaptersAddresses (iphlpapi): быстро, без запуска PowerShell и netsh, не зависит от языка системы.
func osAdapters() []netAdapter {
	const flags = windows.GAA_FLAG_INCLUDE_GATEWAYS | windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST
	size := uint32(16 << 10)
	var buf []byte
	for i := 0; i < 4; i++ {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil
		}
		buf = nil
	}
	if buf == nil {
		return nil
	}
	routes := defaultRouteMetrics()
	best := bestPublicInterfaces()
	var out []netAdapter
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		ad := netAdapter{
			Name:     windows.UTF16PtrToString(a.FriendlyName),
			Desc:     windows.UTF16PtrToString(a.Description),
			Up:       a.OperStatus == windows.IfOperStatusUp,
			Loopback: a.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK,
			Tunnel:   a.IfType == windows.IF_TYPE_TUNNEL,
			Virtual:  a.IfType == ifTypePropVirtual,
			Metric:   a.Ipv4Metric,
		}
		ad.BestPublic = best[a.IfIndex]
		if m, ok := routes[a.IfIndex]; ok { // суммарная метрика маршрута по умолчанию = метрика маршрута + метрика интерфейса
			ad.DefRoute, ad.RouteCost = true, m+a.Ipv4Metric
		}
		for g := a.FirstGatewayAddress; g != nil; g = g.Next {
			if ip := g.Address.IP(); ip != nil {
				ad.Gateways = append(ad.Gateways, append(net.IP(nil), ip...))
			}
		}
		for d := a.FirstDnsServerAddress; d != nil; d = d.Next {
			if ip := d.Address.IP(); ip != nil {
				ad.DNS = append(ad.DNS, append(net.IP(nil), ip...))
			}
		}
		out = append(out, ad)
	}
	return out
}

// osProcesses — имена исполняемых файлов запущенных процессов (снимок Toolhelp32; пути не читаются).
func osProcesses() []string {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	var out []string
	for err = windows.Process32First(snap, &pe); err == nil; err = windows.Process32Next(snap, &pe) {
		out = append(out, windows.UTF16ToString(pe.ExeFile[:]))
	}
	return out
}
