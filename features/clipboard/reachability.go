package clipboard

import (
	"context"
	"errors"
	"time"

	"github.com/YMGPwcca/linkmyphone/runtime/kernel"
)

const peerProbeInterval = 45 * time.Second

// reachabilityAfterProbe decides what the bar may believe.
// A transport error means the phone did not answer. Any answer, even a
// refusal, means the phone is reachable. The response body is never logged.
// A miss does not tear the session down: a slow answer must not drop a copy
// that is still working.
func reachabilityAfterProbe(err error, misses int) (message string, next int) {
	if err != nil {
		return "peer not answering", misses + 1
	}
	return "peer answered", 0
}

func probeReason(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "rejected"
}

func (i *instance) watchPeer(ctx context.Context) {
	if i == nil || i.client == nil {
		return
	}
	timeout := i.requestTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ticker := time.NewTicker(peerProbeInterval)
	defer ticker.Stop()
	misses := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		probeCtx, cancel := context.WithTimeout(ctx, timeout)
		_, err := i.client.Status(probeCtx, "")
		cancel()
		if ctx.Err() != nil {
			return
		}
		message, next := reachabilityAfterProbe(err, misses)
		misses = next
		fields := map[string]string(nil)
		if message != "peer answered" {
			fields = map[string]string{"reason": probeReason(err)}
		}
		kernel.Report(i.reporter, kernel.Event{
			ModuleID: i.moduleID,
			Level:    "info",
			Message:  message,
			Fields:   fields,
		})
	}
}
