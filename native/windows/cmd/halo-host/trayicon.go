package main

import (
	"clash-halo/native/windows/internal/state"
	"clash-halo/native/windows/internal/tray"
)

// trayIcon picks the icon for the given runtime state.
//
// The icon answers one question — "is this machine's traffic being proxied?" —
// so only the two states that actually take traffic over recolour it. A running
// core is *not* enough: the core is started by the UI whether or not the user
// ever flipped the system proxy switch, and colouring the tray green for a core
// nobody is routing through claims something the app is not doing.
//
// Order matters: TUN wins over the system proxy because both can be on, and TUN
// is the stronger claim about where traffic goes.
func trayIcon(s state.Snapshot) []byte {
	switch trayIconKey(s) {
	case "tun":
		return trayIconTun
	case "active":
		return trayIconActive
	}
	return trayIconIdle
}

// applyTrayIcon pushes the icon matching |s| to the notification area.
//
// The icon is only reloaded when the variant actually changes between
// idle / active / tun: loading an .ico costs a temp file and a LoadImage call,
// and a snapshot stream that fires on every log byte would otherwise do it
// continuously. The tooltip is refreshed alongside it because both answer the
// same question ("is it on, and through what?").
var trayIconApplied string

// The return value says whether the variant changed, so the caller can log the
// transition once instead of on every snapshot (which would bury the log the
// tray itself needs to be diagnosable).
func applyTrayIcon(s state.Snapshot) bool {
	key := trayIconKey(s)
	if key == trayIconApplied {
		tray.SetTooltip(trayTooltip(s))
		return false
	}
	trayIconApplied = key
	tray.SetIconAndTooltip(trayIcon(s), trayTooltip(s))
	return true
}

// trayIconKey names the variant trayIcon would pick.
func trayIconKey(s state.Snapshot) string {
	switch {
	case s.CoreState != state.CoreRunning:
		return "idle"
	case s.TunState == state.TunEnabled:
		return "tun"
	case s.SystemProxy.Enabled:
		return "active"
	default:
		return "idle"
	}
}
