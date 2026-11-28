package clipboard

import (
	"context"
	"errors"
	"testing"
)

func TestReachabilityMissDoesNotAskForRecovery(t *testing.T) {
	message, misses := reachabilityAfterProbe(errors.New("timeout"), 1)
	if message != "peer not answering" || misses != 2 {
		t.Fatalf("message=%q misses=%d", message, misses)
	}
}

func TestReachabilityAnswerResets(t *testing.T) {
	message, misses := reachabilityAfterProbe(nil, 2)
	if message != "peer answered" || misses != 0 {
		t.Fatalf("message=%q misses=%d", message, misses)
	}
}

func TestProbeReasonStaysFixed(t *testing.T) {
	if probeReason(nil) != "" {
		t.Fatal("success has no reason")
	}
	if probeReason(context.DeadlineExceeded) != "timeout" {
		t.Fatal("deadline")
	}
	if probeReason(errors.New("clipboard: response correlation id secret")) != "rejected" {
		t.Fatal("rejected")
	}
}
