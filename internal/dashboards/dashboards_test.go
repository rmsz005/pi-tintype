package dashboards

import "testing"

func TestStopIsOneShotAndNeverLocksOut(t *testing.T) {
	r := New()
	r.Seen("phone-tab-1234", "Safari on iPhone", "192.0.2.2", "focus")
	r.Seen("mac-tab-123456", "Chrome on Mac", "192.0.2.3", "live")
	r.Seen("idle-tab-12345", "Chrome on Mac", "192.0.2.3", "idle")
	if l := r.List(); len(l) != 3 {
		t.Fatalf("list = %+v", l)
	}
	if n := r.Stop(nil, "mac-tab-123456", "test"); n != 1 {
		t.Errorf("stopped %d, want only the busy phone", n)
	}
	if !r.Seen("phone-tab-1234", "Safari on iPhone", "192.0.2.2", "focus") {
		t.Error("stopped dashboard wasn't told")
	}
	if r.Seen("phone-tab-1234", "Safari on iPhone", "192.0.2.2", "idle") {
		t.Error("stop was delivered twice")
	}
	if r.Seen("mac-tab-123456", "Chrome on Mac", "192.0.2.3", "live") || r.Seen("idle-tab-12345", "Chrome on Mac", "192.0.2.3", "idle") {
		t.Error("a dashboard that wasn't stopped was told to stop")
	}
	if l := r.List(); len(l) != 3 {
		t.Errorf("stopping removed dashboards from the list: %+v", l)
	}
	if ValidID("bad id!") || !ValidID("phone-tab-1234") {
		t.Error("ValidID")
	}
}
