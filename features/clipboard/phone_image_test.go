package clipboard

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	clipclient "github.com/YMGPwcca/linkmyphone/clipboard"
	"github.com/YMGPwcca/linkmyphone/protocol/app"
	clipproto "github.com/YMGPwcca/linkmyphone/protocol/clipboard"
	"github.com/YMGPwcca/linkmyphone/protocol/dcg"
	wire "github.com/YMGPwcca/linkmyphone/protocol/notifications"
	"github.com/YMGPwcca/linkmyphone/protocol/platform"
	"github.com/YMGPwcca/linkmyphone/transport/relay"
)

type fakeImageLink struct {
	recv chan relay.Received
	sent chan []byte
}

func (f *fakeImageLink) Send(_ context.Context, _, _ string, _ dcg.TransportMessageType, payload []byte) error {
	f.sent <- append([]byte(nil), payload...)
	return nil
}

func (f *fakeImageLink) Received() <-chan relay.Received { return f.recv }

func testSquarePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 232, G: 93, B: 4, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func phoneContentFrame(t *testing.T, contentType string, image []byte) []byte {
	t.Helper()
	variant := binary.AppendUvarint(nil, 8)
	variant = binary.AppendUvarint(variant, 18)
	variant = append(variant, binary.AppendUvarint(nil, 21<<3|2)...)
	variant = append(variant, binary.AppendUvarint(nil, uint64(len(image)))...)
	variant = append(variant, image...)
	entry := binary.AppendUvarint(nil, 1<<3|2)
	key := []byte("image_bytes")
	entry = append(entry, binary.AppendUvarint(nil, uint64(len(key)))...)
	entry = append(entry, key...)
	entry = append(entry, binary.AppendUvarint(nil, 2<<3|2)...)
	entry = append(entry, binary.AppendUvarint(nil, uint64(len(variant)))...)
	entry = append(entry, variant...)
	body := binary.AppendUvarint(nil, 1<<3|2)
	body = append(body, binary.AppendUvarint(nil, uint64(len(entry)))...)
	body = append(body, entry...)
	kind, err := app.Marshal(app.ValueSet{"contentType": contentType})
	if err != nil {
		t.Fatal(err)
	}
	body = append(body, kind...)
	frame, err := platform.MarshalWithHeaderCount(platform.Message{
		Headers: []platform.Header{{Key: platform.HeaderRoute, Value: wire.RoutePhoneContent}},
		Payload: body,
	})
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

func TestClassifyPhoneImageKeepsCopyAndDropsNotification(t *testing.T) {
	raw := testSquarePNG(t)
	action, content, _, _, _, err := classifyPhoneImage(phoneContentFrame(t, "copypaste_metadata", raw), "")
	if err != nil || action != phoneImageApply || !bytes.Equal(content.Image, raw) {
		t.Fatalf("copy action=%v err=%v len=%d", action, err, len(content.Image))
	}
	action, content, _, _, _, err = classifyPhoneImage(phoneContentFrame(t, "notifications", raw), "")
	if action != phoneImageIgnore || len(content.Image) != 0 || err != nil {
		t.Fatalf("notification action=%v err=%v", action, err)
	}
	action, _, _, _, _, err = classifyPhoneImage(phoneContentFrame(t, "copypaste_metadata", nil), "")
	if action != phoneImageSkip || !errors.Is(err, clipclient.ErrContentUnavailable) {
		t.Fatalf("empty copy action=%v err=%v", action, err)
	}
	ok, err := app.MarshalMessage(app.NewResponse("req-1", app.ValueSet{"result": int32(0)}))
	if err != nil {
		t.Fatal(err)
	}
	action, _, id, permission, _, err := classifyPhoneImage(ok, "req-1")
	if err != nil || action != phoneImageReady || id != "req-1" || permission != "absent" {
		t.Fatalf("ready action=%v id=%s permission=%s err=%v", action, id, permission, err)
	}
	denied, err := app.MarshalMessage(app.NewResponse("req-1", app.ValueSet{"result": int32(7)}))
	if err != nil {
		t.Fatal(err)
	}
	action, _, _, _, _, err = classifyPhoneImage(denied, "req-1")
	if err != nil || action != phoneImageRejected {
		t.Fatalf("rejected action=%v err=%v", action, err)
	}
	action, _, _, _, _, err = classifyPhoneImage(ok, "other")
	if err != nil || action != phoneImageIgnore {
		t.Fatalf("foreign response action=%v err=%v", action, err)
	}
}

func TestPhoneImageChannelAppliesCopyAndIgnoresNotification(t *testing.T) {
	link := &fakeImageLink{recv: make(chan relay.Received, 4), sent: make(chan []byte, 1)}
	applied := make(chan []byte, 1)
	skipped := make(chan struct{}, 1)
	readyCh := make(chan string, 1)
	failed := make(chan string, 2)
	noticed := make(chan string, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runPhoneImageChannel(ctx, link, "phone", wire.LocalInfo{
		DisplayName: "LinkMyPhone", AppVersion: "1", InstallationID: "install", RingName: "Public",
	}, time.Second, func(_ context.Context, content clipclient.Content) error {
		applied <- append([]byte(nil), content.Image...)
		return nil
	}, func(error) {
		skipped <- struct{}{}
	}, func(permission, _ string) {
		readyCh <- permission
	}, func(reason string) {
		failed <- reason
	}, func(kind string) {
		noticed <- kind
	})

	var payload []byte
	select {
	case payload = <-link.sent:
	case <-time.After(time.Second):
		t.Fatal("connect was not sent")
	}
	message, err := app.UnmarshalMessage(payload)
	if err != nil {
		t.Fatal(err)
	}
	id, ok := message.Header(platform.HeaderRequestID)
	if !ok || id == "" {
		t.Fatal("connect has no request id")
	}
	configuration, _ := message.Values["configuration"].(app.ValueSet)
	if configuration["ContentTransferCopyPaste"] != true {
		t.Fatal("connect did not ask for phone images")
	}
	response, err := app.MarshalMessage(app.NewResponse(id, app.ValueSet{"result": int32(0)}))
	if err != nil {
		t.Fatal(err)
	}
	link.recv <- relay.Received{Source: "phone", TransportMessageType: dcg.TransportMessageTypeApp, Payload: response}
	select {
	case permission := <-readyCh:
		if permission != "absent" {
			t.Fatalf("permission %s", permission)
		}
	case reason := <-failed:
		t.Fatalf("channel failed: %s", reason)
	case <-time.After(time.Second):
		t.Fatal("channel did not become ready")
	}

	raw := testSquarePNG(t)
	link.recv <- relay.Received{Source: "phone", TransportMessageType: dcg.TransportMessageTypeApp, Payload: phoneContentFrame(t, "notifications", raw)}
	link.recv <- relay.Received{Source: "phone", TransportMessageType: dcg.TransportMessageTypeApp, Payload: phoneContentFrame(t, "copypaste_metadata", raw)}
	select {
	case got := <-applied:
		if !bytes.Equal(got, raw) {
			t.Fatal("applied image differs")
		}
	case <-skipped:
		t.Fatal("image was skipped")
	case <-time.After(time.Second):
		t.Fatal("image was not applied")
	}
	select {
	case <-skipped:
		t.Fatal("notification payload was treated as an image")
	case <-failed:
		t.Fatal("channel failed after the image")
	case kind := <-noticed:
		if kind != "notifications" {
			t.Fatalf("ignored kind %s", kind)
		}
	case <-time.After(time.Second):
		t.Fatal("notification kind was not recorded")
	}
}

func TestDecideImagePullKeepsTextOffTheClipboard(t *testing.T) {
	image := clipclient.Content{Type: clipproto.ItemImage, Image: []byte{1, 2, 3}}
	text := clipclient.Content{Type: clipproto.ItemTextPlain, Text: "segredo"}
	same := decideImagePull(image, nil, image, true)
	if same.apply || same.message != "phone image pull matched local" {
		t.Fatalf("same image: %+v", same)
	}
	fresh := decideImagePull(image, nil, text, true)
	if !fresh.apply {
		t.Fatalf("new image: %+v", fresh)
	}
	empty := decideImagePull(text, clipclient.ErrUnsupportedContent, image, true)
	if empty.apply || empty.message != "phone image pull empty" {
		t.Fatalf("text: %+v", empty)
	}
	if empty.message == "segredo" || fresh.message == "segredo" {
		t.Fatal("text leaked into the decision")
	}
}

func TestPhoneImageChannelStopsWhenClosed(t *testing.T) {
	link := &fakeImageLink{recv: make(chan relay.Received), sent: make(chan []byte, 1)}
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		runPhoneImageChannel(ctx, link, "phone", wire.LocalInfo{ClipboardEnabled: true}, time.Second,
			func(context.Context, clipclient.Content) error { return nil },
			func(error) {}, func(string, string) {}, func(string) {}, func(string) {})
		close(done)
	}()
	close(link.recv)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("closed channel did not stop the listener")
	}
}

func TestImagePermissionIsOnlyYesNoOrAbsent(t *testing.T) {
	yes, err := app.MarshalMessage(app.NewResponse("req-1", app.ValueSet{
		"result":       int32(0),
		"permissions":  app.ValueSet{"notifications": true, "note": "segredo"},
		"capabilities": app.ValueSet{"notifications": int32(2)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	action, _, _, permission, ecr, err := classifyPhoneImage(yes, "req-1")
	if err != nil || action != phoneImageReady || permission != "yes" || ecr != "yes" || ecr == "segredo" {
		t.Fatalf("yes action=%v permission=%s ecr=%s err=%v", action, permission, ecr, err)
	}
	no, err := app.MarshalMessage(app.NewResponse("req-1", app.ValueSet{
		"result":      int32(0),
		"permissions": app.ValueSet{"notifications": false},
	}))
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, permission, ecr, err = classifyPhoneImage(no, "req-1")
	if err != nil || permission != "no" || ecr != "absent" {
		t.Fatalf("no permission=%s ecr=%s err=%v", permission, ecr, err)
	}
	text, err := app.MarshalMessage(app.NewResponse("req-1", app.ValueSet{
		"result":      int32(0),
		"permissions": app.ValueSet{"notifications": "segredo"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, permission, ecr, err = classifyPhoneImage(text, "req-1")
	if err != nil || permission != "absent" || permission == "segredo" || ecr != "absent" {
		t.Fatalf("text permission=%s ecr=%s err=%v", permission, ecr, err)
	}
	hidden, err := app.MarshalMessage(app.NewResponse("req-1", app.ValueSet{
		"result":       int32(0),
		"capabilities": app.ValueSet{"notifications": "segredo"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, _, ecr, err = classifyPhoneImage(hidden, "req-1")
	if err != nil || ecr != "absent" || ecr == "segredo" {
		t.Fatalf("hidden ecr=%s err=%v", ecr, err)
	}
}

func TestReconcileRunsOnlyWhenThePhoneHasNoExistingList(t *testing.T) {
	link := &fakeImageLink{recv: make(chan relay.Received, 2), sent: make(chan []byte, 2)}
	readyCh := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	info := wire.LocalInfo{DisplayName: "LinkMyPhone", AppVersion: "1", InstallationID: "install", RingName: "Public"}
	go runPhoneImageChannel(ctx, link, "phone", info, time.Second,
		func(context.Context, clipclient.Content) error { return nil },
		func(error) {},
		func(_, ecr string) { readyCh <- ecr },
		func(string) {},
		func(string) {},
	)
	connect := readImageSend(t, link)
	connectMsg, err := app.UnmarshalMessage(connect)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := connectMsg.Header(platform.HeaderRequestID)
	response, err := app.MarshalMessage(app.NewResponse(id, app.ValueSet{
		"result":       int32(0),
		"permissions":  app.ValueSet{"notifications": true},
		"capabilities": app.ValueSet{"notifications": int32(0)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	link.recv <- relay.Received{Source: "phone", TransportMessageType: dcg.TransportMessageTypeApp, Payload: response}
	select {
	case ecr := <-readyCh:
		if ecr != "no" {
			t.Fatalf("ecr %s", ecr)
		}
	case <-time.After(time.Second):
		t.Fatal("channel did not become ready")
	}
	reconcile := readImageSend(t, link)
	message, err := app.UnmarshalMessage(reconcile)
	if err != nil {
		t.Fatal(err)
	}
	route, _ := message.Header(platform.HeaderRoute)
	if route != wire.RouteNotifications || message.Values["contentType"] != wire.ContentType {
		t.Fatalf("route %s type %v", route, message.Values["contentType"])
	}
	if message.Values["operation"] != wire.OperationExisting || message.Values["notificationKeysCount"] != int32(0) {
		t.Fatalf("reconcile %#v", message.Values["operation"])
	}
	if _, clear := message.Values["clear"]; clear || message.Values["operation"] == wire.OperationClear {
		t.Fatal("reconcile cleared notifications")
	}
	link.recv <- relay.Received{
		Source: "phone", TransportMessageType: dcg.TransportMessageTypeApp,
		Payload: phoneContentFrame(t, "notifications", testSquarePNG(t)),
	}
	select {
	case <-link.sent:
		t.Fatal("notification was acknowledged")
	case <-time.After(200 * time.Millisecond):
	}
}

func readImageSend(t *testing.T, link *fakeImageLink) []byte {
	t.Helper()
	select {
	case payload := <-link.sent:
		return payload
	case <-time.After(time.Second):
		t.Fatal("nothing was sent")
	}
	return nil
}
