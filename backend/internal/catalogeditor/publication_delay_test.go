package catalogeditor

import (
	"testing"
	"time"
)

func TestPublicationDelay(t *testing.T) {
	for _, tc := range []struct {
		name, from, to string
		ready          bool
		retry, want    time.Duration
	}{
		{"prepared", "check", "create", true, 0, 0},
		{"write submitted", "create", "ozon-poll", false, 0, 20 * time.Second},
		{"still waiting", "ozon-poll", "ozon-poll", true, 0, 20 * time.Second},
		{"explicit delay", "ozon-poll", "ozon-readback", true, 7 * time.Second, 7 * time.Second},
		{"longer backoff", "ozon-poll", "ozon-poll", false, time.Minute, time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := Result{Progress: Progress{Stage: tc.to}, Status: "queued", ReadyForNextStep: tc.ready, RetryAfter: tc.retry}
			if got := publicationDelay("live", tc.from, result); got != tc.want {
				t.Fatalf("delay %v, want %v", got, tc.want)
			}
		})
	}
}
