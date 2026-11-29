package messages

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/YMGPwcca/linkmyphone/protocol/app"
	"github.com/YMGPwcca/linkmyphone/protocol/dcg"
	wire "github.com/YMGPwcca/linkmyphone/protocol/messages"
	"github.com/YMGPwcca/linkmyphone/protocol/platform"
	"github.com/YMGPwcca/linkmyphone/runtime/kernel"
	"github.com/YMGPwcca/linkmyphone/runtime/phonehost"
	"github.com/YMGPwcca/linkmyphone/transport/relay"
)

// smsLink is the already-open phone session. This feature does not listen
// on a network port and does not open a second Microsoft session.
type smsLink interface {
	Send(context.Context, string, string, dcg.TransportMessageType, []byte) error
	Received() <-chan relay.Received
}

type Module struct {
	session  *phonehost.Session
	manifest kernel.Manifest
}

func New(session *phonehost.Session) (*Module, error) {
	if session == nil {
		return nil, errors.New("messages module: phone host session is required")
	}
	manifest, err := Manifest()
	if err != nil {
		return nil, err
	}
	return &Module{session: session, manifest: manifest}, nil
}

func (m *Module) Manifest() kernel.Manifest                { return m.manifest }
func (m *Module) ValidateConfig(raw json.RawMessage) error { _, err := DecodeConfig(raw); return err }

func (m *Module) Start(ctx context.Context, raw json.RawMessage, reporter kernel.Reporter) (kernel.Instance, error) {
	cfg, err := DecodeConfig(raw)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	endpoint, err := m.session.Subscribe(m.manifest.ID, func(message relay.Received) bool {
		return message.Source == m.session.Target.ID && message.TransportMessageType == dcg.TransportMessageTypeApp
	}, phonehost.DefaultSubscriptionQueue)
	if err != nil {
		return nil, errors.New("messages module: subscribe failed")
	}
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	inst := &instance{
		moduleID: m.manifest.ID,
		cancel:   cancel,
		endpoint: endpoint,
		done:     make(chan struct{}),
		errors:   make(chan error),
	}
	go func() {
		defer close(inst.done)
		defer close(inst.errors)
		readOnce(runCtx, endpoint, m.session.Target.ID, cfg.RequestTimeout(), func(message string, fields map[string]string) {
			kernel.Report(reporter, kernel.Event{ModuleID: m.manifest.ID, Level: "info", Message: message, Fields: fields})
		})
		silenceMessaging(endpoint, m.session.Target.ID)
		<-runCtx.Done()
	}()
	return inst, nil
}

type instance struct {
	moduleID string
	cancel   context.CancelFunc
	endpoint *phonehost.Endpoint
	done     chan struct{}
	errors   chan error
	stopOnce sync.Once
}

func (i *instance) Capabilities() []kernel.LiveCapability {
	return []kernel.LiveCapability{{
		ID:              "messages.sms.read",
		ContractVersion: "1.0.0",
		ProviderID:      i.moduleID,
	}}
}

func (i *instance) Errors() <-chan error { return i.errors }

func (i *instance) Stop(ctx context.Context) error {
	i.stopOnce.Do(func() {
		i.cancel()
		if i.endpoint != nil {
			i.endpoint.Close()
		}
	})
	select {
	case <-i.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func readOnce(ctx context.Context, link smsLink, target string, timeout time.Duration, report func(string, map[string]string)) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	connectID, err := requestID()
	if err != nil {
		report(wire.UnavailableLine("unavailable"))
		return
	}
	if err := sendApp(ctx, link, target, wire.RouteConnect, connectID, wire.ConnectRead(connectID), timeout); err != nil {
		if ctx.Err() != nil {
			return
		}
		report(wire.UnavailableLine("unavailable"))
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var syncID string
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			report(wire.UnavailableLine("timeout"))
			return
		case received, ok := <-link.Received():
			if !ok {
				if ctx.Err() != nil {
					return
				}
				report(wire.UnavailableLine("unavailable"))
				return
			}
			outcome, done := classifyFrame(received.Payload, connectID, syncID)
			switch outcome {
			case frameIgnore:
			case framePermission:
				report(wire.UnavailableLine("permission"))
				return
			case frameRejected:
				report(wire.UnavailableLine("rejected"))
				return
			case frameCount:
				report(wire.JournalLine(done))
				return
			case frameAccepted:
				if syncID != "" {
					continue
				}
				syncID, err = requestID()
				if err != nil {
					report(wire.UnavailableLine("unavailable"))
					return
				}
				if err := sendApp(ctx, link, target, wire.RouteChat, syncID, wire.ReadRequest(syncID), timeout); err != nil {
					if ctx.Err() != nil {
						return
					}
					report(wire.UnavailableLine("unavailable"))
					return
				}
			}
		}
	}
}

func sendApp(ctx context.Context, link smsLink, target, route, id string, values app.ValueSet, timeout time.Duration) error {
	payload, err := app.MarshalMessage(app.NewRequest(route, id, values))
	if err != nil {
		return err
	}
	sendCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return link.Send(sendCtx, target, "", dcg.TransportMessageTypeApp, payload)
}

// silenceMessaging asks the phone to drop the message sync after the one
// read. Failure is ignored. The clipboard flag stays on.
func silenceMessaging(link smsLink, target string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	id, err := requestID()
	if err != nil {
		return
	}
	_ = sendApp(ctx, link, target, wire.RouteConnect, id, wire.ConnectStop(id), 2*time.Second)
}

type frameKind int

const (
	frameIgnore frameKind = iota
	frameRejected
	frameAccepted
	framePermission
	frameCount
)

func classifyFrame(payload []byte, connectID, syncID string) (frameKind, int) {
	envelope, err := app.UnmarshalEnvelope(payload)
	if err != nil {
		return frameIgnore, 0
	}
	route, _ := envelope.Header(platform.HeaderRoute)
	switch route {
	case platform.RouteInternalResponse:
		id, _ := envelope.Header(platform.HeaderOriginalRequestID)
		if id != connectID && (syncID == "" || id != syncID) {
			return frameIgnore, 0
		}
	case wire.RouteChat:
		contentType, _, err := app.PeekString(envelope.Payload, "contentType")
		if err != nil || contentType != wire.ContentType {
			return frameIgnore, 0
		}
	default:
		return frameIgnore, 0
	}
	values, err := app.Unmarshal(envelope.Payload)
	if err != nil {
		return frameIgnore, 0
	}
	if n, ok := wire.CountSMS(values); ok {
		return frameCount, n
	}
	headerResult, _ := envelope.Header("result")
	if wire.NeedsPermission(values, headerResult) {
		return framePermission, 0
	}
	if route == platform.RouteInternalResponse {
		code, ok := wire.ResultCode(values["result"])
		if !ok {
			code, ok = wire.HeaderResult(headerResult)
		}
		if ok && code == 0 {
			return frameAccepted, 0
		}
		if ok && code != 0 {
			return frameRejected, 0
		}
	}
	return frameIgnore, 0
}

func requestID() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}
