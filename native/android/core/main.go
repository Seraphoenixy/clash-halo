package main

/*
#include <stdlib.h>
int protectSocket(int fd);
*/
import "C"

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"

	"clash-halo/mihomo"
	"github.com/metacubex/mihomo/component/dialer"
	"github.com/metacubex/mihomo/config"
	constants "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/hub"
	"github.com/metacubex/mihomo/hub/executor"
	"github.com/metacubex/mihomo/hub/route"
	"github.com/metacubex/mihomo/listener"
	"github.com/metacubex/mihomo/tunnel"
	"github.com/metacubex/mihomo/tunnel/statistic"
)

var lock sync.Mutex
var initialized sync.Once

func protect(_ string, _ string, conn syscall.RawConn) error {
	var ok bool
	if err := conn.Control(func(fd uintptr) { ok = C.protectSocket(C.int(fd)) != 0 }); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("VPN 出站套接字保护失败")
	}
	return nil
}

//export haloStart
func haloStart(home *C.char, data unsafe.Pointer, size, fd C.int) (result *C.char) {
	lock.Lock()
	defer lock.Unlock()
	defer func() {
		if recover() != nil {
			result = C.CString("Mihomo 初始化异常")
		}
	}()
	initialized.Do(func() {
		constants.SetHomeDir(C.GoString(home))
		dialer.DefaultSocketHook = protect
		route.SetEmbedMode(true)
	})
	raw, err := mihomo.Compile(C.GoBytes(data, size), int(fd))
	if err != nil {
		return C.CString(err.Error())
	}
	cfg, err := config.Parse(raw)
	if err != nil {
		return C.CString(err.Error())
	}
	// The VPN service owns the original descriptor. The TUN listener closes its copy.
	duplicate, err := syscall.Dup(int(fd))
	if err != nil {
		return C.CString(err.Error())
	}
	syscall.CloseOnExec(duplicate)
	cfg.General.Tun.FileDescriptor = duplicate
	hub.ApplyConfig(cfg)
	if !listener.GetTunConf().Enable {
		return C.CString("Mihomo 未能启动 TUN")
	}
	if listener.GetPorts().MixedPort != cfg.General.MixedPort {
		return C.CString("本地代理端口被占用")
	}
	return nil
}

//export haloStop
func haloStop() {
	lock.Lock()
	defer lock.Unlock()
	tun := listener.GetTunConf()
	tun.Enable = false
	listener.ReCreateTun(tun, tunnel.Tunnel)
	listener.ReCreateMixed(0, tunnel.Tunnel)
	listener.ReCreateHTTP(0, tunnel.Tunnel)
	statistic.DefaultManager.Range(func(c statistic.Tracker) bool { _ = c.Close(); return true })
	route.ReCreateServer(&route.Config{})
	executor.Shutdown()
}

func main() {}
