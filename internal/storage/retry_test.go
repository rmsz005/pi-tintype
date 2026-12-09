package storage

import (
	"testing"
	"time"
)

func TestRetryWaitCapped(t *testing.T) {
	want := []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute}
	for i, w := range want {
		if got := retryWait(i); got != w {
			t.Fatalf("retryWait(%d) = %v, want %v", i, got, w)
		}
	}
	for fails := 0; fails < 1000; fails++ {
		if got := retryWait(fails); got > 5*time.Minute {
			t.Fatalf("retryWait(%d) = %v, above 5 minutes", fails, got)
		}
	}
}
