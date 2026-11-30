package clipboard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/YMGPwcca/linkmyphone/protocol/app"
	proto "github.com/YMGPwcca/linkmyphone/protocol/clipboard"
)

func appendPBBytes(dst []byte, field uint64, value []byte) []byte {
	dst = binary.AppendUvarint(dst, field<<3|2)
	dst = binary.AppendUvarint(dst, uint64(len(value)))
	return append(dst, value...)
}

func copyPastePayload(t *testing.T, contentType string, image []byte) []byte {
	t.Helper()
	variant := binary.AppendUvarint(nil, 8) // PBVariant type field, wire type 0
	variant = binary.AppendUvarint(variant, 18)
	variant = appendPBBytes(variant, 21, image)
	entry := appendPBBytes(nil, 1, []byte("image_bytes"))
	entry = appendPBBytes(entry, 2, variant)
	body := appendPBBytes(nil, 1, entry)
	kind, err := app.Marshal(app.ValueSet{"contentType": contentType})
	if err != nil {
		t.Fatal(err)
	}
	return append(body, kind...)
}

func TestCopyPasteImageAboveDecoderLimitIsKept(t *testing.T) {
	raw := testPNG(t, 256, 256)
	if len(raw) <= 4096 {
		t.Fatalf("fixture is %d bytes; it must exceed the 4096-byte decoder", len(raw))
	}
	payload := copyPastePayload(t, "copypaste_metadata", raw)
	if _, err := app.Unmarshal(payload); !errors.Is(err, app.ErrMalformed) {
		t.Fatalf("full decode accepted the image: %v", err)
	}
	got, err := ContentFromCopyPaste(payload)
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != proto.ItemImage || !bytes.Equal(got.Image, raw) {
		t.Fatalf("png not preserved, type=%v len=%d", got.Type, len(got.Image))
	}
}

func TestCopyPasteIgnoresNotificationPayload(t *testing.T) {
	raw := testPNG(t, 8, 8)
	payload := copyPastePayload(t, "notifications", raw)
	_, err := ContentFromCopyPaste(payload)
	if !errors.Is(err, ErrContentUnavailable) {
		t.Fatalf("notification payload returned %v", err)
	}
}

func TestCopyPasteAcceptsTheClipboardScenarioAndRejectsNotices(t *testing.T) {
	raw := testPNG(t, 8, 8)
	scenario, err := app.Marshal(app.ValueSet{"scenario": "CLIPBOARD_CHANGED"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := app.Marshal(app.ValueSet{"scenario": "segredo"})
	if err != nil {
		t.Fatal(err)
	}
	command := append(copyPastePayload(t, "phoneCommand", raw), scenario...)
	got, err := ContentFromCopyPaste(command)
	if err != nil || got.Type != proto.ItemImage || !bytes.Equal(got.Image, raw) {
		t.Fatalf("command image err=%v type=%v", err, got.Type)
	}
	named := copyPastePayload(t, "copypaste_metadata_content", raw)
	got, err = ContentFromCopyPaste(named)
	if err != nil || !bytes.Equal(got.Image, raw) {
		t.Fatalf("named image err=%v", err)
	}
	notice := append(copyPastePayload(t, "notifications", raw), scenario...)
	if _, err = ContentFromCopyPaste(notice); !errors.Is(err, ErrContentUnavailable) {
		t.Fatalf("notice returned %v", err)
	}
	unmarked := append(copyPastePayload(t, "phoneCommand", raw), other...)
	if _, err = ContentFromCopyPaste(unmarked); !errors.Is(err, ErrContentUnavailable) {
		t.Fatalf("unmarked command returned %v", err)
	}
}

func TestCopyPasteWithoutImageIsUnavailable(t *testing.T) {
	kind, err := app.Marshal(app.ValueSet{"contentType": "copypaste_metadata"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ContentFromCopyPaste(kind)
	if !errors.Is(err, ErrContentUnavailable) {
		t.Fatalf("missing image returned %v", err)
	}
}

func TestCopyPasteJPEGIsNormalizedToPNG(t *testing.T) {
	decoded, err := png.Decode(bytes.NewReader(testPNG(t, 4, 4)))
	if err != nil {
		t.Fatal(err)
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, decoded, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	got, err := ContentFromCopyPaste(copyPastePayload(t, "copypaste_metadata", encoded.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != proto.ItemImage || len(got.Image) == 0 || bytes.Equal(got.Image, encoded.Bytes()) {
		t.Fatal("jpeg was not normalized to png")
	}
	if err := got.Validate(); err != nil {
		t.Fatal(err)
	}
}
