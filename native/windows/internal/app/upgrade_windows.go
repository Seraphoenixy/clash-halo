package app

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"clash-halo/native/windows/internal/state"
	"clash-halo/native/windows/internal/sysproxy"
	"golang.org/x/sys/windows"
)

// Only an installer that observed an active, owned proxy can request a
// handoff. The original WinINet values stay in the host snapshot.
type upgradeProxy struct {
	NodeID     string `json:"nodeId"`
	ConfigHash string `json:"configHash"`
	Endpoint   string `json:"endpoint"`
}

func SaveUpgradeProxy(path string, s state.Snapshot, current sysproxy.State) error {
	p := s.SystemProxy
	if s.CoreState != state.CoreRunning || !s.CoreWanted || s.TunState == state.TunEnabled || s.TunState == state.TunPending ||
		s.ConfigHash == "" || !p.Enabled || !p.Restorable || p.AppliedProxyEnable != 1 || p.Endpoint == "" || p.AppliedValue != p.Endpoint ||
		!current.Enable || current.Server != p.Endpoint {
		return nil
	}
	raw, err := json.Marshal(upgradeProxy{s.ActiveNodeID, s.ConfigHash, p.Endpoint})
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0600)
}

// Read and consume the installer handoff before serving IPC. A normal
// startup also reconciles the previous host's snapshot with the registry.
func (a *App) prepareProxyResume() {
	path := filepath.Join(a.Paths.Root, "upgrade-proxy.json")
	raw, err := os.ReadFile(path)
	var upgrade upgradeProxy
	valid := err == nil && os.Remove(path) == nil && json.Unmarshal(raw, &upgrade) == nil
	snap := a.Store.Snapshot()
	p := snap.SystemProxy
	if !p.Enabled {
		return
	}
	cur, readErr := a.Proxy.Read()
	if readErr != nil || (cur.Enable && cur.Server == p.AppliedValue && p.AppliedProxyEnable == 1) {
		return
	}
	_, _ = a.Store.Update(clearProxyOwnership)
	if !valid || !snap.CoreWanted || !p.Restorable || p.AppliedProxyEnable != 1 ||
		upgrade.ConfigHash == "" || upgrade.ConfigHash != snap.ConfigHash || upgrade.NodeID != snap.ActiveNodeID ||
		upgrade.Endpoint != p.Endpoint || p.AppliedValue != p.Endpoint || cur.Enable != (p.PreviousEnable != 0) || cur.Server != p.PreviousValue {
		return
	}
	a.pendingProxy = &snap
}

// GetExtendedTcpTable, TCP_TABLE_OWNER_PID_LISTENER, AF_INET. A successful
// dial alone cannot tell which process acquired the port during the upgrade.
var tcpOwners = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

func ownsMixedListener(pid, port int) bool {
	if pid <= 0 || port <= 0 || port > 65535 {
		return false
	}
	size := uint32(16 << 10)
	for attempt := 0; attempt < 3 && size > 0 && size < 16<<20; attempt++ {
		buf := make([]byte, size)
		code, _, _ := tcpOwners.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, 3, 0)
		if code == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if code != 0 || len(buf) < 4 {
			return false
		}
		// MIB_TCPTABLE_OWNER_PID has a DWORD count and 24-byte IPv4 rows.
		n := binary.LittleEndian.Uint32(buf)
		rows := buf[4:]
		for ; n > 0 && len(rows) >= 24; n-- {
			if binary.BigEndian.Uint32(rows[4:]) == 0x7f000001 && int(binary.BigEndian.Uint16(rows[8:])) == port && int(binary.LittleEndian.Uint32(rows[20:])) == pid {
				return true
			}
			rows = rows[24:]
		}
		return false
	}
	return false
}

func (a *App) resumeUpgradeProxy() {
	a.proxyMu.Lock()
	defer a.proxyMu.Unlock()
	prior := a.pendingProxy
	a.pendingProxy = nil
	if prior == nil {
		return
	}
	snap := a.Store.Snapshot()
	if !snap.CoreWanted || snap.CoreState != state.CoreRunning || snap.CorePID <= 0 || snap.SystemProxy.Enabled ||
		snap.ConfigHash != prior.ConfigHash || snap.ActiveNodeID != prior.ActiveNodeID || snap.TunState == state.TunEnabled || snap.TunState == state.TunPending {
		return
	}
	raw := verifiedConfig(a.activeConfigPath(), snap.ConfigHash)
	port := mixedInboundPort(string(raw))
	p := prior.SystemProxy
	if port <= 0 || port > 65535 || p.Endpoint != fmt.Sprintf("127.0.0.1:%d", port) {
		a.Log.Writef("[host] 覆盖安装后配置或混合端口不匹配，跳过系统代理恢复")
		return
	}
	deadline := time.Now().Add(6 * time.Second)
	for {
		select {
		case <-a.quitCh:
			return
		default:
		}
		if a.Supervisor.Pid() != snap.CorePID || !a.Store.Snapshot().CoreWanted {
			return
		}
		if ownsMixedListener(snap.CorePID, port) {
			break
		}
		if time.Now().After(deadline) {
			a.Log.Writef("[host] 覆盖安装后内核未监听 %s，系统代理保持关闭", p.Endpoint)
			return
		}
		time.Sleep(80 * time.Millisecond)
	}
	// Reverse the shutdown restoration only if Windows still holds exactly
	// the previous routing settings. Keep the original rollback record.
	previous := sysproxy.State{Enable: p.PreviousEnable != 0, Server: p.PreviousValue}
	applied := sysproxy.State{Enable: true, Server: p.Endpoint}
	cur, err := a.Proxy.Read()
	if err != nil || cur.Enable != previous.Enable || cur.Server != previous.Server {
		a.Log.Writef("[host] 升级期间系统代理设置已变化，跳过恢复")
		return
	}
	changed, err := a.Proxy.RestoreIfUnchanged(previous, applied)
	if err != nil || !changed {
		a.Log.Writef("[host] 覆盖安装后未能恢复系统代理：%v", err)
		return
	}
	_, _ = a.Store.Update(func(s *state.Snapshot) { s.SystemProxy = p })
	a.Log.Writef("[host] 覆盖安装后已恢复系统代理 %s pid=%d", p.Endpoint, snap.CorePID)
}
