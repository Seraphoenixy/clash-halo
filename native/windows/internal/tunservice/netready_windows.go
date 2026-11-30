//go:build windows

package tunservice

import (
	"net"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// physicalDefaultRouteExists reports whether Windows has a default route on an
// interface other than the tunnel.
//
// A running TUN always has its own 0.0.0.0/0 route, so checking for "a default
// route" would always succeed. The point of the probe is the physical side:
// after a resume it is the only evidence that restarting sing-box can work.
func physicalDefaultRouteExists(tunAdapter string) bool {
	tunIndex := -1
	if list, err := net.Interfaces(); err == nil {
		for _, iface := range list {
			if strings.EqualFold(iface.Name, strings.TrimSpace(tunAdapter)) {
				tunIndex = iface.Index
				break
			}
		}
	}
	for _, family := range []uint16{uint16(windows.AF_INET), uint16(windows.AF_INET6)} {
		var table *windows.MibIpForwardTable2
		if err := windows.GetIpForwardTable2(family, &table); err != nil || table == nil {
			continue
		}
		ok := hasPhysicalDefaultRoute(table.Rows(), tunIndex)
		windows.FreeMibTable(unsafe.Pointer(table))
		if ok {
			return true
		}
	}
	return false
}

// hasPhysicalDefaultRoute is the table-only half of the probe, kept separate
// so the rule can be tested without depending on the machine's live routes.
func hasPhysicalDefaultRoute(rows []windows.MibIpForwardRow2, tunIndex int) bool {
	for _, row := range rows {
		if row.DestinationPrefix.PrefixLength != 0 {
			continue
		}
		if int(row.InterfaceIndex) == tunIndex {
			continue
		}
		if row.Loopback != 0 {
			continue
		}
		return true
	}
	return false
}

// physicalEgressReachable reports whether a TCP connection can leave through
// the physical adapter named tunAdapter's peer.
//
// Each dial is bound to the adapter's own address. Without that binding the
// connection would follow the default route into the tunnel, and the answer
// would describe the tunnel rather than the network beneath it — which is
// exactly the confusion this check exists to avoid.
//
// IPv4 is tried first. When IPv4 cannot leave, IPv6 gets a turn: an
// IPv6-only uplink has no usable IPv4 source, and calling the network
// "unreachable" from that fact alone would keep the watchdog from restarting
// a broken tunnel on exactly the machines where a restart still helps.
func physicalEgressReachable(adapter string, timeout time.Duration) bool {
	return probePhysicalEgress(
		func() net.IP { return physicalIPv4(adapter) },
		func() net.IP { return physicalIPv6(adapter) },
		func(network string, local net.IP, target string) bool {
			dialer := net.Dialer{
				Timeout:   timeout,
				LocalAddr: &net.TCPAddr{IP: local},
			}
			conn, err := dialer.Dial(network, target)
			if err != nil {
				return false
			}
			_ = conn.Close()
			return true
		},
	)
}

// probePhysicalEgress is the decision half of the physical probe, kept
// separate so the IPv4-then-IPv6 order can be tested without a live network.
// An address resolver that returns nil skips its leg; the network counts as
// unreachable when neither leg dials successfully.
func probePhysicalEgress(v4Addr, v6Addr func() net.IP, dial func(network string, local net.IP, target string) bool) bool {
	if local := v4Addr(); local != nil && dial("tcp4", local, physicalProbeTarget) {
		return true
	}
	if local := v6Addr(); local != nil && dial("tcp6", local, physicalProbeTarget6) {
		return true
	}
	return false
}

// physicalIPv4 returns the IPv4 address of the adapter that carries the
// physical default route.
//
// It is deliberately route-driven rather than "any adapter that is not the
// tunnel": a machine with a hotspot, a VPN client or a disconnected-but-up
// adapter has several candidates, and binding to the wrong one would make a
// working network look broken.
func physicalIPv4(tunAdapter string) net.IP {
	tunIndex := -1
	list, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range list {
		if strings.EqualFold(iface.Name, strings.TrimSpace(tunAdapter)) {
			tunIndex = iface.Index
			break
		}
	}
	// Without the tunnel's index the "not the tunnel" filter cannot exclude
	// anything, and a wrong pick would describe the tunnel instead of the
	// network beneath it.
	if tunIndex < 0 {
		return nil
	}
	var table *windows.MibIpForwardTable2
	if err := windows.GetIpForwardTable2(uint16(windows.AF_INET), &table); err != nil || table == nil {
		return nil
	}
	bestIndex, bestMetric := -1, ^uint32(0)
	for _, row := range table.Rows() {
		if row.DestinationPrefix.PrefixLength != 0 || row.Loopback != 0 {
			continue
		}
		if int(row.InterfaceIndex) == tunIndex {
			continue
		}
		// Windows compares routes by route metric + interface metric, so
		// ranking rows by row.Metric alone can crown the wrong adapter on a
		// multi-homed machine whose interface metrics differ.
		metric := effectiveRouteMetric(uint16(windows.AF_INET), row)
		if metric >= bestMetric {
			continue
		}
		bestIndex, bestMetric = int(row.InterfaceIndex), metric
	}
	windows.FreeMibTable(unsafe.Pointer(table))
	if bestIndex < 0 {
		return nil
	}
	iface, err := net.InterfaceByIndex(bestIndex)
	if err != nil {
		return nil
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return nil
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		// An APIPA (169.254/16) address proves the adapter has no working
		// IPv4 network yet; binding to it would just guarantee a failed dial.
		if !ok || ipNet.IP.To4() == nil || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
			continue
		}
		return ipNet.IP.To4()
	}
	return nil
}

// physicalIPv6 returns a global IPv6 address of the adapter that carries the
// best IPv6 physical default route, for the IPv6 fallback probe.
//
// Selection mirrors physicalIPv4, including the effective-metric ranking.
// Link-local and ULA sources are skipped: they cannot reach an internet
// target, and returning one would trade a false "unreachable" for a dial that
// can never succeed.
func physicalIPv6(tunAdapter string) net.IP {
	tunIndex := -1
	list, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range list {
		if strings.EqualFold(iface.Name, strings.TrimSpace(tunAdapter)) {
			tunIndex = iface.Index
			break
		}
	}
	if tunIndex < 0 {
		return nil
	}
	var table *windows.MibIpForwardTable2
	if err := windows.GetIpForwardTable2(uint16(windows.AF_INET6), &table); err != nil || table == nil {
		return nil
	}
	bestIndex, bestMetric := -1, ^uint32(0)
	for _, row := range table.Rows() {
		if row.DestinationPrefix.PrefixLength != 0 || row.Loopback != 0 {
			continue
		}
		if int(row.InterfaceIndex) == tunIndex {
			continue
		}
		metric := effectiveRouteMetric(uint16(windows.AF_INET6), row)
		if metric >= bestMetric {
			continue
		}
		bestIndex, bestMetric = int(row.InterfaceIndex), metric
	}
	windows.FreeMibTable(unsafe.Pointer(table))
	if bestIndex < 0 {
		return nil
	}
	iface, err := net.InterfaceByIndex(bestIndex)
	if err != nil {
		return nil
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return nil
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP.To4() != nil {
			continue
		}
		if ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() || ipNet.IP.IsPrivate() {
			continue
		}
		return ipNet.IP
	}
	return nil
}

// effectiveRouteMetric returns the value Windows actually uses to rank routes:
// the row's metric offset plus the interface metric from the per-family
// interface row. A failed lookup degrades to the row metric so the caller
// keeps the old ranking instead of discarding the route.
func effectiveRouteMetric(family uint16, row windows.MibIpForwardRow2) uint32 {
	var iface windows.MibIpInterfaceRow
	iface.Family = family
	iface.InterfaceIndex = row.InterfaceIndex
	if err := windows.GetIpInterfaceEntry(&iface); err != nil {
		return row.Metric
	}
	return row.Metric + iface.Metric
}
