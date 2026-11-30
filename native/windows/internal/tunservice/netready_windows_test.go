package tunservice

import (
	"net"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestHasPhysicalDefaultRouteIgnoresTheTunnel(t *testing.T) {
	defaultRoute := func(ifIndex uint32, loopback uint8) windows.MibIpForwardRow2 {
		row := windows.MibIpForwardRow2{InterfaceIndex: ifIndex, Loopback: loopback}
		row.DestinationPrefix.PrefixLength = 0
		return row
	}
	subnet := func(ifIndex uint32) windows.MibIpForwardRow2 {
		row := windows.MibIpForwardRow2{InterfaceIndex: ifIndex}
		row.DestinationPrefix.PrefixLength = 24
		return row
	}

	const tunIndex = 16
	const wlanIndex = 3

	if hasPhysicalDefaultRoute([]windows.MibIpForwardRow2{defaultRoute(tunIndex, 0)}, tunIndex) {
		t.Fatal("the tunnel's own default route must not count as physical")
	}
	if !hasPhysicalDefaultRoute([]windows.MibIpForwardRow2{defaultRoute(tunIndex, 0), defaultRoute(wlanIndex, 0)}, tunIndex) {
		t.Fatal("a physical default route was not recognised")
	}
	if hasPhysicalDefaultRoute([]windows.MibIpForwardRow2{subnet(tunIndex), subnet(wlanIndex)}, tunIndex) {
		t.Fatal("a subnet route was mistaken for a default route")
	}
	if hasPhysicalDefaultRoute([]windows.MibIpForwardRow2{defaultRoute(tunIndex, 0), defaultRoute(1, 1)}, tunIndex) {
		t.Fatal("a loopback default route must not count")
	}
}

// The physical probe must bind to the non-tunnel adapter. With no such
// adapter there is nothing to bind to, and the answer must be "unreachable"
// rather than falling back to the default route (which is the tunnel).
func TestPhysicalEgressNeedsAPhysicalAdapter(t *testing.T) {
	if physicalEgressReachable("this-adapter-does-not-exist", 50*time.Millisecond) {
		t.Fatal("a missing physical adapter must not report a reachable network")
	}
}

// The probe must not give up while IPv4 is down but IPv6 can still leave
// through the same physical adapter: an IPv6-only uplink would otherwise look
// like a dead network and suppress the watchdog's restart.
func TestProbePhysicalEgressFallsBackToIPv6(t *testing.T) {
	v4 := net.ParseIP("192.168.31.126")
	v6 := net.ParseIP("2408:8207:1234::5")
	dialled := []string{}
	dial := func(network string, local net.IP, target string) bool {
		dialled = append(dialled, network)
		return network == "tcp6"
	}
	if !probePhysicalEgress(func() net.IP { return v4 }, func() net.IP { return v6 }, dial) {
		t.Fatal("a working IPv6 path must be accepted when IPv4 cannot leave")
	}
	if len(dialled) != 2 || dialled[0] != "tcp4" || dialled[1] != "tcp6" {
		t.Fatalf("probe order = %v, want tcp4 then tcp6", dialled)
	}

	bothDown := func(network string, local net.IP, target string) bool { return false }
	if probePhysicalEgress(func() net.IP { return v4 }, func() net.IP { return v6 }, bothDown) {
		t.Fatal("two failed dials must report an unreachable network")
	}
}

// A missing source address must skip its dial entirely: dialling unbound
// would follow the default route into the tunnel, which is what the physical
// probe exists to avoid.
func TestProbePhysicalEgressNeverDialsWithoutAnAddress(t *testing.T) {
	calls := 0
	dial := func(network string, local net.IP, target string) bool {
		calls++
		return true
	}
	if probePhysicalEgress(func() net.IP { return nil }, func() net.IP { return nil }, dial) {
		t.Fatal("no source address must mean unreachable")
	}
	if calls != 0 {
		t.Fatalf("dial called %d times without a source address", calls)
	}
}
