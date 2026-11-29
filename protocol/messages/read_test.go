package messages

import (
	"strings"
	"testing"

	"github.com/YMGPwcca/linkmyphone/protocol/app"
)

func TestReadRequestDoesNotSend(t *testing.T) {
	values := ReadRequest("corr-1")
	raw, err := app.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := app.Unmarshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["requestType"]; ok {
		t.Fatal("read request carries requestType")
	}
	if _, ok := decoded["body"]; ok {
		t.Fatal("read request carries a body")
	}
	if _, ok := decoded["recipients"]; ok {
		t.Fatal("read request carries recipients")
	}
	if decoded["contentType"] != ContentType {
		t.Fatalf("contentType=%v", decoded["contentType"])
	}
	cfg, ok := decoded["configuration"].(app.ValueSet)
	if !ok {
		t.Fatal("configuration missing")
	}
	if cfg["MessagingSend"] != false || cfg["MessagingSync"] != true {
		t.Fatalf("configuration=%v", cfg)
	}
	blob := string(raw)
	if strings.Contains(blob, "fixture-text") || strings.Contains(blob, "fixture-address") {
		t.Fatal("request picked up fixture text")
	}
}

func TestCountSMSUsesIdsAndDropsTheText(t *testing.T) {
	values := app.ValueSet{
		"contentType":     ContentType,
		"messagingSmsIds": []int64{11, 12},
		"bodies":          []string{"fixture-text"},
		"fromAddresses":   []string{"fixture-address"},
	}
	n, ok := CountSMS(values)
	if !ok || n != 2 {
		t.Fatalf("count=%d ok=%v", n, ok)
	}
	message, fields := JournalLine(n)
	line := message + " sms=" + fields["sms"]
	if strings.Contains(line, "fixture-text") || strings.Contains(line, "fixture-address") {
		t.Fatalf("journal kept the message: %s", line)
	}
	if fields["sms"] != "2" {
		t.Fatalf("field=%q", fields["sms"])
	}
}

func TestCountSMSReadsRecordedRows(t *testing.T) {
	values := app.ValueSet{
		"contentType":   ContentType,
		"messageIds":    []int64{7},
		"bodies":        []string{"fixture-text"},
		"fromAddresses": []string{"fixture-address"},
	}
	n, ok := CountSMS(values)
	if !ok || n != 1 {
		t.Fatalf("count=%d ok=%v", n, ok)
	}
}

func TestCountSMSIgnoresASendFrame(t *testing.T) {
	values := app.ValueSet{
		"contentType": ContentType,
		"requestType": int32(2),
		"messageIds":  []int64{1},
		"body":        "fixture-text",
	}
	if n, ok := CountSMS(values); ok || n != 0 {
		t.Fatalf("send frame counted as %d ok=%v", n, ok)
	}
}

func TestEmptyIDListIsAZeroCount(t *testing.T) {
	n, ok := CountSMS(app.ValueSet{
		"contentType":     ContentType,
		"messagingSmsIds": []int64{},
	})
	if !ok || n != 0 {
		t.Fatalf("count=%d ok=%v", n, ok)
	}
}

func TestUnavailableReasonStaysOnTheAllowlist(t *testing.T) {
	_, fields := UnavailableLine("secret-body")
	if fields["reason"] != "unavailable" {
		t.Fatalf("reason=%q", fields["reason"])
	}
	_, fields = UnavailableLine("timeout")
	if fields["reason"] != "timeout" {
		t.Fatalf("reason=%q", fields["reason"])
	}
	_, fields = UnavailableLine("permission")
	if fields["reason"] != "permission" {
		t.Fatalf("reason=%q", fields["reason"])
	}
}

func TestConnectReadAnnouncesSyncAndDoesNotSend(t *testing.T) {
	values := ConnectRead("corr-1")
	raw, err := app.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := app.Unmarshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if decoded["contentType"] != "connect" {
		t.Fatalf("contentType=%v", decoded["contentType"])
	}
	if _, ok := decoded["requestType"]; ok || decoded["body"] != nil || decoded["recipients"] != nil {
		t.Fatal("connect announcement can send")
	}
	cfg, _ := decoded["configuration"].(app.ValueSet)
	if cfg["MessagingSync"] != true || cfg["MessagingSend"] != false || cfg["ContentTransferCopyPaste"] != true {
		t.Fatalf("configuration=%v", cfg)
	}
	seq, _ := decoded["sequenceNumbers"].(app.ValueSet)
	if seq["sms"] != int64(-1) {
		t.Fatalf("sequence=%v", seq)
	}
}

func TestConnectStopTurnsSyncOff(t *testing.T) {
	decoded := mustRoundTrip(t, ConnectStop("corr-1"))
	cfg, _ := decoded["configuration"].(app.ValueSet)
	if cfg["MessagingSync"] != false || cfg["MessagingSend"] != false || cfg["ContentTransferCopyPaste"] != true {
		t.Fatalf("configuration=%v", cfg)
	}
	if _, ok := decoded["sequenceNumbers"]; ok {
		t.Fatal("stop announcement asks for ids")
	}
}

func TestNeedsPermissionReadsThePhoneFlag(t *testing.T) {
	denied := app.ValueSet{
		"result":      int32(0),
		"permissions": app.ValueSet{"messaging": false},
		"bodies":      []string{"fixture-text"},
	}
	if !NeedsPermission(denied, "") {
		t.Fatal("permissions.messaging false was ignored")
	}
	if NeedsPermission(app.ValueSet{"result": int32(0), "permissions": app.ValueSet{"messaging": true}}, "") {
		t.Fatal("a granted flag was treated as a refusal")
	}
	if !NeedsPermission(app.ValueSet{"result": int32(ResultNeedsPermission)}, "") {
		t.Fatal("result 7 was ignored")
	}
	if !NeedsPermission(app.ValueSet{}, "9") {
		t.Fatal("header result 9 was ignored")
	}
	if NeedsPermission(app.ValueSet{"result": int32(0)}, "") {
		t.Fatal("a plain success was a refusal")
	}
}

func mustRoundTrip(t *testing.T, values app.ValueSet) app.ValueSet {
	t.Helper()
	raw, err := app.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := app.Unmarshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}
