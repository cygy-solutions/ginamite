package image

import (
	"errors"
	"fmt"
)

// MaxPixels is the maximum number of pixels of an image saved, 50 megapixels, read from its header before it is
// decoded: a small file can declare huge dimensions and exhaust the memory once decoded.
const MaxPixels = 50_000_000

// ErrInvalidImage is returned when the file is not an image that can be saved: it can not be decoded, its extension is
// not a supported format, or it has too many pixels. It is a fault of the file sent by the client, not of the server.
var ErrInvalidImage = errors.New("invalid image")

// ErrTooManyPixels is returned when an image has more pixels than MaxPixels. It wraps ErrInvalidImage.
var ErrTooManyPixels = fmt.Errorf("%w: the image has too many pixels", ErrInvalidImage)

const (
	suffix1x    = ""
	suffix2x    = "@2x"
	suffixFull  = ""
	suffixSmall = "-small"
	suffixThumb = "-thumb"
)
