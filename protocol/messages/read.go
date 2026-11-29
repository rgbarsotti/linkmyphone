// Package messages is the read-only SMS slice of the Phone Link chat route.
// It builds one sync request and counts SMS rows. It does not send a message,
// place a call, or return message text or addresses.
package messages

import (
	"strconv"

	"github.com/YMGPwcca/linkmyphone/protocol/app"
)

const (
	RouteChat   = "/chat/v1"
	ContentType = "messaging"
	SubMessages = "messages"
)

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
	if content, ok := values["contentType"].(string); ok && content != "" && content != ContentType {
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
	case "timeout", "rejected", "unavailable":
	default:
		reason = "unavailable"
	}
	return "sms read unavailable", map[string]string{"reason": reason}
}
