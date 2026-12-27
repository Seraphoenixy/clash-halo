package app

import (
	"time"

	"clash-halo/native/windows/internal/contract"
	"clash-halo/native/windows/internal/state"
)

// The supervisor calls this on the exited child's wait goroutine. Release both
// locks between attempts so stop, config changes and TUN can supersede a retry.
func (a *App) onCoreExit(pid int, reason string) {
	var retry coreRecovery
	for {
		a.applyMu.Lock()
		a.tunMu.Lock()
		delay := a.recoveryStep(pid, reason, &retry)
		a.tunMu.Unlock()
		a.applyMu.Unlock()
		if delay == 0 {
			return
		}
		select {
		case <-a.quitCh:
			return
		case <-time.After(delay):
		}
	}
}

type coreRecovery struct {
	id         uint64
	configHash string
	nodeID     string
}

func (a *App) recoveryStep(pid int, reason string, retry *coreRecovery) time.Duration {
	select {
	case <-a.quitCh:
		return 0
	default:
	}
	s := a.Store.Snapshot()
	if a.Supervisor.Running() || s.TunState == state.TunPending || s.TunState == state.TunEnabled {
		return 0
	}
	if retry.id == 0 {
		if s.CorePID != pid || s.CoreState != state.CoreRunning {
			return 0
		}
		a.recoveryID++
		*retry = coreRecovery{a.recoveryID, s.ConfigHash, s.ActiveNodeID}
		_, _ = a.Store.Update(func(sn *state.Snapshot) {
			sn.CoreState, sn.CorePID = state.CoreFailed, 0
			sn.LastErrorCode, sn.LastErrorMsg = contract.ErrCoreNotRunning, reason
		})
	} else {
		if retry.id != a.recoveryID || !s.CoreWanted || s.CoreState != state.CoreFailed ||
			s.ConfigHash != retry.configHash || s.ActiveNodeID != retry.nodeID {
			return 0
		}
		path := a.activeConfigPath()
		if verifiedConfig(path, s.ConfigHash) == nil {
			_, _ = a.Store.Update(func(sn *state.Snapshot) {
				sn.LastErrorCode, sn.LastErrorMsg = contract.ErrConfigInvalid, "当前配置已变化或不可读取，停止自动重启"
			})
			return 0
		}
		next, err := a.Supervisor.Start(path)
		if err == nil {
			_, _ = a.Store.Update(func(sn *state.Snapshot) {
				sn.CoreState, sn.CorePID = state.CoreRunning, next
				sn.CoreRestarts++
				sn.LastErrorCode, sn.LastErrorMsg = "", ""
			})
			a.Log.Writef("[host] 内核已自动重启 pid=%d", next)
			return 0
		}
		a.Log.Writef("[host] 内核自动重启失败: %v", err)
	}
	if !s.CoreWanted {
		return 0
	}
	delay, ok := a.Supervisor.NextBackoff(time.Now())
	if !ok {
		message := a.Supervisor.LastExit()
		_, _ = a.Store.Update(func(sn *state.Snapshot) { sn.LastErrorMsg = message })
		a.Log.Writef("[host] %s", message)
		return 0
	}
	a.Log.Writef("[host] 内核将在 %s 后重试", delay)
	return delay
}
