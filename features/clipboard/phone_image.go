package clipboard

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	clipclient "github.com/YMGPwcca/linkmyphone/clipboard"
	"github.com/YMGPwcca/linkmyphone/protocol/app"
	"github.com/YMGPwcca/linkmyphone/protocol/dcg"
	wire "github.com/YMGPwcca/linkmyphone/protocol/notifications"
	"github.com/YMGPwcca/linkmyphone/protocol/platform"
	"github.com/YMGPwcca/linkmyphone/runtime/kernel"
	"github.com/YMGPwcca/linkmyphone/runtime/phonehost"
	"github.com/YMGPwcca/linkmyphone/transport/relay"
)

const (
	phoneImageRetryStart = 2 * time.Second
	phoneImageRetryMax   = time.Minute
)

// imageTransport is the APP half of an already-open phone session. It does
// not listen on a network port.
type imageTransport interface {
	Send(context.Context, string, string, dcg.TransportMessageType, []byte) error
	Received() <-chan relay.Received
}

type phoneImageAction int

const (
	phoneImageIgnore phoneImageAction = iota
	phoneImageApply
	phoneImageSkip
	phoneImageReady
	phoneImageRejected
)

func matcherForPhoneImages(target string) phonehost.Matcher {
	return func(message relay.Received) bool {
		if target != "" && message.Source != target {
			return false
		}
		return message.TransportMessageType == dcg.TransportMessageTypeApp
	}
}

func (i *instance) runPhoneImages(ctx context.Context) {
	if i.session == nil {
		return
	}
	endpoint, err := i.session.Subscribe(
		i.moduleID+".copypaste",
		matcherForPhoneImages(i.session.Target.ID),
		phonehost.DefaultSubscriptionQueue,
	)
	if err != nil {
		i.noteImage("phone image channel unavailable", "unavailable")
		return
	}
	defer endpoint.Close()
	info := wire.LocalInfo{
		DisplayName:      "LinkMyPhone",
		AppVersion:       i.session.AppVersion,
		InstallationID:   i.session.InstallationID,
		RingName:         i.session.RingName,
		ClipboardEnabled: true,
	}
	if info.AppVersion == "" {
		info.AppVersion = phonehost.DefaultAppVersion
	}
	if info.RingName == "" {
		info.RingName = phonehost.DefaultRingName
	}
	timeout := i.requestTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	runPhoneImageChannel(ctx, endpoint, i.session.Target.ID, info, timeout, func(ctx context.Context, content clipclient.Content) error {
		return i.applyPhoneImage(ctx, content)
	}, func(err error) {
		i.reportImageSkip(err)
	}, func() {
		_, state := i.session.ClipboardState()
		i.session.MarkClipboardConnected(state)
		i.noteImage("phone image channel ready", "")
	}, func(reason string) {
		i.noteImage("phone image channel unavailable", reason)
	})
}

func (i *instance) applyPhoneImage(ctx context.Context, content clipclient.Content) error {
	var generation uint64
	if i.client != nil {
		generation = i.client.ReserveLocalGeneration()
		discardQueuedPublishesBefore(i.publishQueue, generation)
	}
	if i.local == nil {
		return clipclient.ErrUnsupportedContent
	}
	if err := i.local.WriteContent(ctx, content); err != nil {
		return err
	}
	fields := map[string]string{
		"bytes":     fmt.Sprint(content.Size()),
		"mime_type": content.MIME(),
	}
	if i.client != nil {
		fields["generation"] = fmt.Sprint(generation)
	}
	kernel.Report(i.reporter, kernel.Event{
		ModuleID: i.moduleID,
		Level:    "sync",
		Message:  "phone -> Linux applied clipboard",
		Fields:   fields,
	})
	return nil
}

func (i *instance) reportImageSkip(err error) {
	if err == nil {
		return
	}
	if errors.Is(err, clipclient.ErrContentTooLarge) || errors.Is(err, clipclient.ErrUnsupportedContent) || errors.Is(err, clipclient.ErrContentUnavailable) {
		i.reportSkip(err)
		return
	}
	i.noteImage("clipboard content skipped", "unavailable")
}

func (i *instance) noteImage(message, reason string) {
	switch reason {
	case "", "timeout", "rejected", "unavailable":
	default:
		return
	}
	level := "info"
	if reason != "" {
		level = "warning"
	}
	fields := map[string]string{}
	if reason != "" {
		fields["reason"] = reason
	}
	kernel.Report(i.reporter, kernel.Event{ModuleID: i.moduleID, Level: level, Message: message, Fields: fields})
}

func runPhoneImageChannel(
	ctx context.Context,
	link imageTransport,
	target string,
	info wire.LocalInfo,
	timeout time.Duration,
	apply func(context.Context, clipclient.Content) error,
	skip func(error),
	ready func(),
	unavailable func(string),
) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	delay := phoneImageRetryStart
	var pending string
	connected := false
	arm := time.NewTimer(0)
	defer arm.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-arm.C:
			if connected {
				continue
			}
			if pending != "" {
				pending = ""
				unavailable("timeout")
				resetTimer(arm, delay)
				delay = nextImageDelay(delay)
				continue
			}
			id, err := sendImageConnect(ctx, link, target, info, timeout)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				unavailable(imageFailReason(err))
				resetTimer(arm, delay)
				delay = nextImageDelay(delay)
				continue
			}
			pending = id
			resetTimer(arm, timeout)
		case message, ok := <-link.Received():
			if !ok {
				return
			}
			action, content, id, err := classifyPhoneImage(message.Payload, pending)
			switch action {
			case phoneImageApply:
				if applyErr := apply(ctx, content); applyErr != nil {
					skip(applyErr)
				}
			case phoneImageSkip:
				skip(err)
			case phoneImageReady:
				if id != pending {
					continue
				}
				pending = ""
				connected = true
				delay = phoneImageRetryStart
				stopTimer(arm)
				ready()
			case phoneImageRejected:
				if id != pending {
					continue
				}
				pending = ""
				connected = false
				unavailable("rejected")
				resetTimer(arm, delay)
				delay = nextImageDelay(delay)
			}
		}
	}
}

func sendImageConnect(ctx context.Context, link imageTransport, target string, info wire.LocalInfo, timeout time.Duration) (string, error) {
	id, err := newRequestID()
	if err != nil {
		return "", err
	}
	info.ClipboardEnabled = true
	values, err := wire.ConnectRequest(info, id, nil, nil)
	if err != nil {
		return "", err
	}
	payload, err := app.MarshalMessage(app.NewRequest(wire.RouteConnect, id, values))
	if err != nil {
		return "", err
	}
	sendCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := link.Send(sendCtx, target, "", dcg.TransportMessageTypeApp, payload); err != nil {
		return "", err
	}
	return id, nil
}

func classifyPhoneImage(payload []byte, pending string) (phoneImageAction, clipclient.Content, string, error) {
	envelope, err := app.UnmarshalEnvelope(payload)
	if err != nil {
		return phoneImageIgnore, clipclient.Content{}, "", nil
	}
	route, _ := envelope.Header(platform.HeaderRoute)
	switch route {
	case platform.RouteInternalResponse:
		id, _ := envelope.Header(platform.HeaderOriginalRequestID)
		if pending == "" || id != pending {
			return phoneImageIgnore, clipclient.Content{}, "", nil
		}
		values, err := app.Unmarshal(envelope.Payload)
		if err != nil {
			return phoneImageRejected, clipclient.Content{}, id, nil
		}
		status, ok := values["result"].(int32)
		if !ok || status != 0 {
			return phoneImageRejected, clipclient.Content{}, id, nil
		}
		return phoneImageReady, clipclient.Content{}, id, nil
	case wire.RoutePhoneContent:
		content, err := clipclient.ContentFromCopyPaste(envelope.Payload)
		if err == nil {
			return phoneImageApply, content, "", nil
		}
		if errors.Is(err, clipclient.ErrContentTooLarge) || errors.Is(err, clipclient.ErrUnsupportedContent) {
			return phoneImageSkip, clipclient.Content{}, "", err
		}
		kind, found, peekErr := app.PeekString(envelope.Payload, "contentType")
		if peekErr == nil && found && kind == "copypaste_metadata" {
			return phoneImageSkip, clipclient.Content{}, "", clipclient.ErrContentUnavailable
		}
		return phoneImageIgnore, clipclient.Content{}, "", nil
	default:
		return phoneImageIgnore, clipclient.Content{}, "", nil
	}
}

func imageFailReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "timeout"
	}
	return "unavailable"
}

func nextImageDelay(current time.Duration) time.Duration {
	next := current * 2
	if next > phoneImageRetryMax || next < current {
		return phoneImageRetryMax
	}
	return next
}

func resetTimer(timer *time.Timer, delay time.Duration) {
	stopTimer(timer)
	timer.Reset(delay)
}

func stopTimer(timer *time.Timer) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
}

func newRequestID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}
