// Package messages is the read-only SMS slice of the Phone Link chat route.
// It builds one sync request and counts SMS rows. It does not send a message,
// place a call, or return message text or addresses.
package messages

import (
	"strconv"

	"github.com/YMGPwcca/linkmyphone/protocol/app"
)

const (
	RouteChat    = "/chat/v1"
	RouteConnect = "/connect/v1"
	ContentType  = "messaging"
	SubMessages  = "messages"
	// Result codes from the public Mac client (nnnlog/phone-link, engine/crates/app/src/consts).
	// 7 is NeedsPermission. 9 is NeedsInitialPermission. Both mean the phone
	// app has not been allowed to read messages.
	ResultNeedsPermission        int32 = 7
	ResultNeedsInitialPermission int32 = 9
)

// ConnectRead is the connect announcement the phone expects before a chat
// sync. MessagingSync asks for the list. MessagingSend stays false.
// sequenceNumbers.sms of -1 means this computer has no saved cursor, so the
// phone may send the current ids. Clipboard transfer stays on so this
// announcement does not drop the copy channel. There is no body and no
// recipient.
func ConnectRead(correlation string) app.ValueSet {
	return app.ValueSet{
		"correlationVector": correlation,
		"contentType":       "connect",
		"configuration":     readConfiguration(true),
		"sequenceNumbers":   app.ValueSet{"sms": int64(-1)},
	}
}

// ConnectStop tells the phone to stop the message sync when the switch goes
// off. It does not ask for ids. Clipboard transfer stays on.
func ConnectStop(correlation string) app.ValueSet {
	return app.ValueSet{
		"correlationVector": correlation,
		"contentType":       "connect",
		"configuration":     readConfiguration(false),
	}
}

func readConfiguration(sync bool) app.ValueSet {
	return app.ValueSet{
		"AudioInfoSyncEnabled":     false,
		"ContentTransferCopyPaste": true,
		"MessagingSync":            sync,
		"MessagingMassText":        false,
		"MessagingSend":            false,
		"MessagingRcsReceive":      false,
		"MessagingRcsSend":         false,
	}
}

// ReadRequest is one SMS sync. It has no requestType, no body and no recipients.
// MessagingSend stays false so the phone is not asked to accept an outbound text.
func ReadRequest(correlation string) app.ValueSet {
	return app.ValueSet{
		"correlationVector": correlation,
		"contentType":       ContentType,
		"subcontentTypes":   []string{SubMessages},
		"configuration": app.ValueSet{
			"MessagingSync":       true,
			"MessagingMassText":   false,
			"MessagingSend":       false,
			"MessagingRcsReceive": false,
			"MessagingRcsSend":    false,
		},
	}
}

// NeedsPermission reports that the phone refused the read because the
// Link to Windows app is not allowed to read messages. A missing flag is
// not a refusal: the phone may omit it when the read is allowed.
func NeedsPermission(values app.ValueSet, headerResult string) bool {
	if values != nil {
		if perms, ok := values["permissions"].(app.ValueSet); ok {
			if granted, ok := perms["messaging"].(bool); ok && !granted {
				return true
			}
		}
		if code, ok := resultCode(values["result"]); ok && permissionCode(code) {
			return true
		}
	}
	if code, ok := resultCodeFromHeader(headerResult); ok && permissionCode(code) {
		return true
	}
	return false
}

func permissionCode(code int32) bool {
	return code == ResultNeedsPermission || code == ResultNeedsInitialPermission
}

// ResultCode reads a response result when it is a 32-bit or 64-bit integer.
func ResultCode(value any) (int32, bool) { return resultCode(value) }

func resultCode(value any) (int32, bool) {
	switch n := value.(type) {
	case int32:
		return n, true
	case int64:
		if n > 1<<31-1 || n < -1<<31 {
			return 0, false
		}
		return int32(n), true
	default:
		return 0, false
	}
}

// HeaderResult reads a textual result header made only of digits.
func HeaderResult(header string) (int32, bool) { return resultCodeFromHeader(header) }

func resultCodeFromHeader(header string) (int32, bool) {
	if header == "" || len(header) > 4 {
		return 0, false
	}
	var n int32
	for _, c := range header {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int32(c-'0')
	}
	return n, true
}

// CountSMS returns how many SMS ids the frame carries.
// A send-shaped frame (requestType set) is not a count.
// Message text and addresses are ignored and are not part of the result.
func CountSMS(values app.ValueSet) (int, bool) {
	if values == nil {
		return 0, false
	}
	if _, send := values["requestType"]; send {
		return 0, false
	}
	if content, ok := values["contentType"].(string); ok && content != "" && content != ContentType && content != "connect" {
		return 0, false
	}
	if n, ok := idLen(values["messagingSmsIds"]); ok {
		return n, true
	}
	if n, ok := idLen(values["messageIds"]); ok {
		return n, true
	}
	return 0, false
}

func idLen(value any) (int, bool) {
	switch ids := value.(type) {
	case []int64:
		return len(ids), true
	case []int32:
		return len(ids), true
	default:
		return 0, false
	}
}

// JournalLine is the only line the reader may print. The count is digits.
func JournalLine(count int) (string, map[string]string) {
	if count < 0 {
		count = 0
	}
	return "sms read count", map[string]string{"sms": strconv.Itoa(count)}
}

// UnavailableLine is the line used when the phone does not answer a read.
// reason is one of timeout, rejected, unavailable.
func UnavailableLine(reason string) (string, map[string]string) {
	switch reason {
	case "timeout", "rejected", "unavailable", "permission":
	default:
		reason = "unavailable"
	}
	return "sms read unavailable", map[string]string{"reason": reason}
}
