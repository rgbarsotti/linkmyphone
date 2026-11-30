package clipboard

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"time"

	clipclient "github.com/YMGPwcca/linkmyphone/clipboard"
	"github.com/YMGPwcca/linkmyphone/protocol/app"
	clipproto "github.com/YMGPwcca/linkmyphone/protocol/clipboard"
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
	go i.pullPhoneImageOnce(ctx)
	delay := phoneImageRetryStart
	for {
		if ctx.Err() != nil {
			return
		}
		endpoint, err := i.session.Subscribe(
			i.moduleID+".copypaste",
			matcherForPhoneImages(i.session.Target.ID),
			phonehost.DefaultSubscriptionQueue,
		)
		if err != nil {
			i.noteImage("phone image channel unavailable", "unavailable")
			if !waitImage(ctx, delay) {
				return
			}
			delay = nextImageDelay(delay)
			continue
		}
		info := i.phoneImageInfo()
		timeout := i.requestTimeout
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		runPhoneImageChannel(ctx, endpoint, i.session.Target.ID, info, timeout, func(ctx context.Context, content clipclient.Content) error {
			return i.applyPhoneImage(ctx, content)
		}, func(err error) {
			i.reportImageSkip(err)
		}, func(permission, ecr string) {
			_, state := i.session.ClipboardState()
			i.session.MarkClipboardConnected(state)
			i.noteImagePermission(permission, ecr)
		}, func(reason string) {
			i.noteImage("phone image channel unavailable", reason)
		}, func(kind string) {
			i.noteImageKind("phone content ignored", kind)
		})
		endpoint.Close()
		if ctx.Err() != nil {
			return
		}
		i.noteImage("phone image channel unavailable", "unavailable")
		if !waitImage(ctx, delay) {
			return
		}
		delay = nextImageDelay(delay)
	}
}

func (i *instance) phoneImageInfo() wire.LocalInfo {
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
	return info
}

func (i *instance) pullPhoneImageOnce(ctx context.Context) {
	if i.client == nil {
		return
	}
	for attempt := 0; attempt < 2; attempt++ {
		delay := 2 * time.Second
		if attempt == 1 {
			delay = 8 * time.Second
		}
		if !waitImage(ctx, delay) {
			return
		}
		content, err := i.client.PullCurrentImage(ctx)
		var local clipclient.Content
		haveLocal := false
		if i.local != nil {
			if current, readErr := i.local.ReadContent(ctx); readErr == nil {
				local = current
				haveLocal = true
			}
		}
		decision := decideImagePull(content, err, local, haveLocal)
		if decision.retry && attempt == 0 {
			continue
		}
		if decision.apply {
			if applyErr := i.applyPhoneImage(ctx, content); applyErr != nil {
				i.reportImageSkip(applyErr)
			}
			return
		}
		i.noteImage(decision.message, decision.reason)
		return
	}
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

var phoneContentKindToken = regexp.MustCompile(`^[A-Za-z0-9_]{1,40}$`)

func (i *instance) noteImagePermission(permission, ecr string) {
	kernel.Report(i.reporter, kernel.Event{
		ModuleID: i.moduleID,
		Level:    "info",
		Message:  "phone image channel ready",
		Fields: map[string]string{
			"permission": fixedYesNo(permission),
			"ecr":        fixedYesNo(ecr),
		},
	})
}

func fixedYesNo(word string) string {
	switch word {
	case "yes", "no", "absent":
		return word
	default:
		return "absent"
	}
}

func imagePermission(values app.ValueSet) string {
	perms, ok := values["permissions"].(app.ValueSet)
	if !ok {
		return "absent"
	}
	flag, ok := perms["notifications"].(bool)
	if !ok {
		return "absent"
	}
	if flag {
		return "yes"
	}
	return "no"
}

func (i *instance) noteImageKind(message, kind string) {
	if !phoneContentKindToken.MatchString(kind) {
		kind = "other"
	}
	kernel.Report(i.reporter, kernel.Event{
		ModuleID: i.moduleID,
		Level:    "info",
		Message:  message,
		Fields:   map[string]string{"kind": kind},
	})
}

func phoneContentKind(payload []byte) string {
	envelope, err := app.UnmarshalEnvelope(payload)
	if err != nil {
		return ""
	}
	route, _ := envelope.Header(platform.HeaderRoute)
	if route != wire.RoutePhoneContent {
		return ""
	}
	kind, found, err := app.PeekString(envelope.Payload, "contentType")
	if err != nil || !found || !phoneContentKindToken.MatchString(kind) {
		return "other"
	}
	return kind
}

func waitImage(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func runPhoneImageChannel(
	ctx context.Context,
	link imageTransport,
	target string,
	info wire.LocalInfo,
	timeout time.Duration,
	apply func(context.Context, clipclient.Content) error,
	skip func(error),
	ready func(string, string),
	unavailable func(string),
	notice func(string),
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
			action, content, id, permission, ecr, err := classifyPhoneImage(message.Payload, pending)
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
				if ecr == "no" {
					if sendErr := sendImageReconcile(ctx, link, target, info, timeout); sendErr != nil {
						if ctx.Err() != nil {
							return
						}
						unavailable(imageFailReason(sendErr))
					}
				}
				ready(permission, ecr)
			case phoneImageRejected:
				if id != pending {
					continue
				}
				pending = ""
				connected = false
				unavailable("rejected")
				resetTimer(arm, delay)
				delay = nextImageDelay(delay)
			case phoneImageIgnore:
				if notice != nil {
					if kind := phoneContentKind(message.Payload); kind != "" {
						notice(kind)
					}
				}
			}
		}
	}
}

type imagePullDecision struct {
	apply   bool
	retry   bool
	message string
	reason  string
}

func decideImagePull(content clipclient.Content, pullErr error, local clipclient.Content, haveLocal bool) imagePullDecision {
	if pullErr != nil {
		if errors.Is(pullErr, clipclient.ErrUnsupportedContent) || errors.Is(pullErr, clipclient.ErrContentUnavailable) {
			return imagePullDecision{message: "phone image pull empty"}
		}
		if errors.Is(pullErr, context.DeadlineExceeded) || errors.Is(pullErr, context.Canceled) {
			return imagePullDecision{retry: true, message: "phone image pull unavailable", reason: "timeout"}
		}
		return imagePullDecision{retry: true, message: "phone image pull unavailable", reason: "unavailable"}
	}
	if content.Type != clipproto.ItemImage || len(content.Image) == 0 {
		return imagePullDecision{message: "phone image pull empty"}
	}
	if haveLocal && local.Equal(content) {
		return imagePullDecision{message: "phone image pull matched local"}
	}
	return imagePullDecision{apply: true}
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

func classifyPhoneImage(payload []byte, pending string) (phoneImageAction, clipclient.Content, string, string, string, error) {
	envelope, err := app.UnmarshalEnvelope(payload)
	if err != nil {
		return phoneImageIgnore, clipclient.Content{}, "", "", "", nil
	}
	route, _ := envelope.Header(platform.HeaderRoute)
	switch route {
	case platform.RouteInternalResponse:
		id, _ := envelope.Header(platform.HeaderOriginalRequestID)
		if pending == "" || id != pending {
			return phoneImageIgnore, clipclient.Content{}, "", "", "", nil
		}
		values, err := app.Unmarshal(envelope.Payload)
		if err != nil {
			return phoneImageRejected, clipclient.Content{}, id, "", "", nil
		}
		status, ok := values["result"].(int32)
		if !ok || status != 0 {
			return phoneImageRejected, clipclient.Content{}, id, "", "", nil
		}
		return phoneImageReady, clipclient.Content{}, id, imagePermission(values), imageECR(values), nil
	case wire.RoutePhoneContent:
		content, err := clipclient.ContentFromCopyPaste(envelope.Payload)
		if err == nil {
			return phoneImageApply, content, "", "", "", nil
		}
		if errors.Is(err, clipclient.ErrContentTooLarge) || errors.Is(err, clipclient.ErrUnsupportedContent) {
			return phoneImageSkip, clipclient.Content{}, "", "", "", err
		}
		kind, found, peekErr := app.PeekString(envelope.Payload, "contentType")
		if peekErr == nil && found && kind == "copypaste_metadata" {
			return phoneImageSkip, clipclient.Content{}, "", "", "", clipclient.ErrContentUnavailable
		}
		return phoneImageIgnore, clipclient.Content{}, "", "", "", nil
	default:
		return phoneImageIgnore, clipclient.Content{}, "", "", "", nil
	}
}

func imageECR(values app.ValueSet) string {
	caps, ok := values["capabilities"].(app.ValueSet)
	if !ok {
		return "absent"
	}
	flag, ok := caps["notifications"].(int32)
	if !ok {
		return "absent"
	}
	if flag&2 != 0 {
		return "yes"
	}
	return "no"
}

func sendImageReconcile(ctx context.Context, link imageTransport, target string, info wire.LocalInfo, timeout time.Duration) error {
	id, err := newRequestID()
	if err != nil {
		return err
	}
	values, err := wire.ReconcileRequest(info, id, nil, nil)
	if err != nil {
		return err
	}
	payload, err := app.MarshalMessage(app.NewRequest(wire.RouteNotifications, id, values))
	if err != nil {
		return err
	}
	sendCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return link.Send(sendCtx, target, "", dcg.TransportMessageTypeApp, payload)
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
