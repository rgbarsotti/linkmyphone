package clipboard

import (
	"errors"

	"github.com/YMGPwcca/linkmyphone/protocol/app"
)

const copyPasteContentType = "copypaste_metadata"

// ContentFromCopyPaste reads a phone gallery image from the legacy APP
// payload. The image bytes sit beside a clipboard marker. A notification
// payload is never read, even when it also carries an image.
func ContentFromCopyPaste(payload []byte) (Content, error) {
	kind, found, err := app.PeekString(payload, "contentType")
	if err != nil {
		return Content{}, err
	}
	if found && kind == "notifications" {
		return Content{}, ErrContentUnavailable
	}
	if !clipboardFrame(kind, found, payload) {
		return Content{}, ErrContentUnavailable
	}
	raw, found, err := app.PeekBytes(payload, "image_bytes", MaxImageInputBytes)
	if err != nil {
		if errors.Is(err, app.ErrByteArrayLimit) {
			return Content{}, ErrContentTooLarge
		}
		return Content{}, err
	}
	if !found || len(raw) == 0 {
		return Content{}, ErrContentUnavailable
	}
	return normalizeImage(raw, MaxImageInputBytes)
}

func clipboardFrame(kind string, found bool, payload []byte) bool {
	if found && (kind == copyPasteContentType || kind == "copypaste_metadata_content") {
		return true
	}
	scenario, ok, err := app.PeekString(payload, "scenario")
	if err != nil || !ok {
		return false
	}
	switch scenario {
	case "copypaste_metadata", "copypaste_metadata_content", "CLIPBOARD_CHANGED":
		return true
	default:
		return false
	}
}
