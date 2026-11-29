package clipboard

import (
	"errors"

	"github.com/YMGPwcca/linkmyphone/protocol/app"
)

const copyPasteContentType = "copypaste_metadata"

// ContentFromCopyPaste reads a phone gallery image from the legacy APP
// payload. Samsung sends that image as image_bytes beside contentType
// copypaste_metadata. Any other content type, including notifications, is
// left untouched and reported as unavailable.
func ContentFromCopyPaste(payload []byte) (Content, error) {
	kind, found, err := app.PeekString(payload, "contentType")
	if err != nil {
		return Content{}, err
	}
	if !found || kind != copyPasteContentType {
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
