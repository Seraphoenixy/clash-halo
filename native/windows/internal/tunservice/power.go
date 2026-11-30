package tunservice

// Windows power-management event types delivered through
// SERVICE_CONTROL_POWEREVENT. They are declared here rather than pulled from a
// dependency because x/sys/windows exposes the service control code but not
// the PBT_APM* event values.
const (
	pbtAPMResumeCritical  = 0x0006
	pbtAPMResumeSuspend   = 0x0007
	pbtAPMResumeAutomatic = 0x0012
)

// IsResumePowerEvent reports whether eventType means the machine has woken.
//
// Both the automatic and the user-session resume notifications are accepted:
// a service normally sees only the automatic one, and a console run used for
// diagnostics sees the suspend variant. Handling both keeps the two modes in
// agreement without restarting twice, because ScheduleResumeRecovery debounces.
func IsResumePowerEvent(eventType uint32) bool {
	switch eventType {
	case pbtAPMResumeCritical, pbtAPMResumeSuspend, pbtAPMResumeAutomatic:
		return true
	default:
		return false
	}
}
