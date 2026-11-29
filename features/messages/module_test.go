package messages

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/YMGPwcca/linkmyphone/protocol/app"
	"github.com/YMGPwcca/linkmyphone/protocol/dcg"
	wire "github.com/YMGPwcca/linkmyphone/protocol/messages"
	"github.com/YMGPwcca/linkmyphone/transport/relay"
)

type fakeLink struct {
	sent chan []byte
	recv chan relay.Received
}

func (f *fakeLink) Send(ctx context.Context, target, sessionID string, kind dcg.TransportMessageType, payload []byte) error {
	if target != "phone" || sessionID != "" || kind != dcg.TransportMessageTypeApp {
		return context.Canceled
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case f.sent <- append([]byte(nil), payload...):
		return nil
	}
}

func (f *fakeLink) Received() <-chan relay.Received { return f.recv }

func TestReadOnceCountsARecordedFrameAndDropsTheText(t *testing.T) {
	link := &fakeLink{sent: make(chan []byte, 1), recv: make(chan relay.Received, 1)}
	lines := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go readOnce(ctx, link, "phone", time.Second, func(message string, fields map[string]string) {
		line := message
		if fields != nil {
			line += " sms=" + fields["sms"] + " reason=" + fields["reason"]
		}
		lines <- line
	})

	var sent []byte
	select {
	case sent = <-link.sent:
	case <-time.After(time.Second):
		t.Fatal("read was not sent")
	}
	request, err := app.UnmarshalMessage(sent)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := request.Values["requestType"]; ok {
		t.Fatal("sent frame can send")
	}
	if _, ok := request.Values["body"]; ok || request.Values["recipients"] != nil {
		t.Fatal("sent frame carries message text")
	}
	id, _ := request.Header("_requestId")
	reply, err := app.MarshalMessage(app.NewResponse(id, app.ValueSet{
		"result":          int32(0),
		"contentType":     wire.ContentType,
		"messagingSmsIds": []int64{11, 12, 13},
		"bodies":          []string{"fixture-text"},
		"fromAddresses":   []string{"fixture-address"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	link.recv <- relay.Received{Source: "phone", TransportMessageType: dcg.TransportMessageTypeApp, Payload: reply}

	select {
	case line := <-lines:
		if !strings.Contains(line, "sms read count") || !strings.Contains(line, "sms=3") {
			t.Fatalf("line=%q", line)
		}
		if strings.Contains(line, "fixture-text") || strings.Contains(line, "fixture-address") {
			t.Fatalf("line kept the message: %q", line)
		}
	case <-time.After(time.Second):
		t.Fatal("count was not reported")
	}
}

func TestRecordedSendFrameIsNotARead(t *testing.T) {
	payload, err := app.MarshalMessage(app.NewRequest(wire.RouteChat, "send-1", app.ValueSet{
		"contentType": wire.ContentType,
		"requestType": int32(2),
		"body":        "fixture-text",
		"recipients":  []string{"fixture-address"},
		"messageIds":  []int64{1},
	}))
	if err != nil {
		t.Fatal(err)
	}
	kind, n := classifyFrame(payload, "send-1", "")
	if kind != frameIgnore || n != 0 {
		t.Fatalf("kind=%d n=%d", kind, n)
	}
}

func TestPermissionFlagStopsBeforeTheChatRequest(t *testing.T) {
	link := &fakeLink{sent: make(chan []byte, 2), recv: make(chan relay.Received, 1)}
	lines := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go readOnce(ctx, link, "phone", time.Second, func(message string, fields map[string]string) {
		lines <- message + " reason=" + fields["reason"]
	})
	sent := awaitSent(t, link)
	request, err := app.UnmarshalMessage(sent)
	if err != nil {
		t.Fatal(err)
	}
	route, _ := request.Header("_route")
	if route != wire.RouteConnect {
		t.Fatalf("route=%s", route)
	}
	if _, ok := request.Values["body"]; ok || request.Values["recipients"] != nil || request.Values["requestType"] != nil {
		t.Fatal("announcement can send")
	}
	id, _ := request.Header("_requestId")
	reply, err := app.MarshalMessage(app.NewResponse(id, app.ValueSet{
		"result":        int32(0),
		"permissions":   app.ValueSet{"messaging": false},
		"bodies":        []string{"fixture-text"},
		"fromAddresses": []string{"fixture-address"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	link.recv <- relay.Received{Source: "phone", TransportMessageType: dcg.TransportMessageTypeApp, Payload: reply}
	select {
	case line := <-lines:
		if !strings.Contains(line, "sms read unavailable") || !strings.Contains(line, "reason=permission") {
			t.Fatalf("line=%q", line)
		}
		if strings.Contains(line, "fixture-text") || strings.Contains(line, "fixture-address") {
			t.Fatalf("line kept the message: %q", line)
		}
	case <-time.After(time.Second):
		t.Fatal("permission was not reported")
	}
	select {
	case extra := <-link.sent:
		t.Fatalf("chat request followed a refusal: %d bytes", len(extra))
	case <-time.After(50 * time.Millisecond):
	}
}

func TestAcceptedConnectThenCountsTheRecordedIds(t *testing.T) {
	link := &fakeLink{sent: make(chan []byte, 2), recv: make(chan relay.Received, 2)}
	lines := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go readOnce(ctx, link, "phone", time.Second, func(message string, fields map[string]string) {
		line := message
		if fields != nil {
			line += " sms=" + fields["sms"] + " reason=" + fields["reason"]
		}
		lines <- line
	})
	first := awaitSent(t, link)
	connect, err := app.UnmarshalMessage(first)
	if err != nil {
		t.Fatal(err)
	}
	connectID, _ := connect.Header("_requestId")
	okReply, err := app.MarshalMessage(app.NewResponse(connectID, app.ValueSet{
		"result":      int32(0),
		"permissions": app.ValueSet{"messaging": true},
	}))
	if err != nil {
		t.Fatal(err)
	}
	link.recv <- relay.Received{Payload: okReply}
	second := awaitSent(t, link)
	chat, err := app.UnmarshalMessage(second)
	if err != nil {
		t.Fatal(err)
	}
	route, _ := chat.Header("_route")
	if route != wire.RouteChat {
		t.Fatalf("route=%s", route)
	}
	if chat.Values["requestType"] != nil || chat.Values["body"] != nil {
		t.Fatal("sync can send")
	}
	ids, err := app.MarshalMessage(app.NewRequest(wire.RouteChat, "push-1", app.ValueSet{
		"contentType":     wire.ContentType,
		"messagingSmsIds": []int64{4, 5},
		"bodies":          []string{"fixture-text"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	link.recv <- relay.Received{Payload: ids}
	select {
	case line := <-lines:
		if !strings.Contains(line, "sms read count") || !strings.Contains(line, "sms=2") {
			t.Fatalf("line=%q", line)
		}
		if strings.Contains(line, "fixture-text") {
			t.Fatalf("line kept the message: %q", line)
		}
	case <-time.After(time.Second):
		t.Fatal("count was not reported")
	}
}

func awaitSent(t *testing.T, link *fakeLink) []byte {
	t.Helper()
	select {
	case sent := <-link.sent:
		return sent
	case <-time.After(time.Second):
		t.Fatal("request was not sent")
		return nil
	}
}

func TestConfigRejectsASendSwitch(t *testing.T) {
	if _, err := DecodeConfig([]byte(`{"send":true}`)); err == nil {
		t.Fatal("send config was accepted")
	}
}
