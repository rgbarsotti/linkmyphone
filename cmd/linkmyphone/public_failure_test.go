package main

import "testing"

func TestPublicFailureDropsHTTPBody(t *testing.T) {
	err := errString("phonehost: peer presence: bootstrap: wake peer: dcg: service returned HTTP 403: secret-body")
	got := publicFailure(err)
	if got != "phonehost: peer presence: bootstrap: wake peer: dcg: service returned HTTP 403" {
		t.Fatalf("got %q", got)
	}
}

func TestPublicFailureKeepsShortLocalError(t *testing.T) {
	got := publicFailure(errString("clipboard module: poll Linux clipboard: unavailable"))
	if got != "clipboard module: poll Linux clipboard: unavailable" {
		t.Fatalf("got %q", got)
	}
}

type errString string

func (e errString) Error() string { return string(e) }
