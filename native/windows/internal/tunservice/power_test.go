package tunservice

import "testing"

func TestIsResumePowerEvent(t *testing.T) {
	for _, eventType := range []uint32{
		pbtAPMResumeCritical,
		pbtAPMResumeSuspend,
		pbtAPMResumeAutomatic,
	} {
		if !IsResumePowerEvent(eventType) {
			t.Fatalf("event 0x%x should mean resume", eventType)
		}
	}
	for _, eventType := range []uint32{0x0004, 0x0011, 0} {
		if IsResumePowerEvent(eventType) {
			t.Fatalf("event 0x%x must not mean resume", eventType)
		}
	}
}
