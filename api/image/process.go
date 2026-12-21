package image

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"

	"github.com/cygy-solutions/ginamite/common/log"
)

// save decodes the image src, then saves each of its versions in directoryDest, scaled to fit in its size if fitIn is
// true, or to fill it otherwise. It returns ErrInvalidImage if the extension of src is not a supported format, or if
// the image has too many pixels or can not be decoded, and another error if it can not be read or saved.
func save(src, directoryDest string, width, height int, saveSmallVersion, saveThumbVersion, fitIn bool) (*Versions, error) {
	decoded, err := decode(src)
	if errors.Is(err, ErrInvalidImage) {
		// A fault of the file sent by the client, not of the server.
		log.Warn("unable to accept a file image",
			"path", src,
			"error", err.Error(),
		)
		return nil, err
	}
	if err != nil {
		log.Error("unable to open a file image",
			"path", src,
			"error", err.Error(),
		)
		return nil, err
	}

	versions := NewVersions(src, width, height, directoryDest, saveSmallVersion, saveThumbVersion)
	properties := versions.All()

	for _, property := range properties {
		// create the destination directory.
		directory := filepath.Dir(property.AbsolutePath)
		if _, err := os.Stat(directory); os.IsNotExist(err) {
			if err := os.MkdirAll(directory, 0o750); err != nil {
				log.Error("unable to create directory",
					"path", directory,
					"error", err.Error(),
				)
			}
		}

		resize := fill
		if fitIn {
			resize = fit
		}

		if err := write(resize(decoded, property.Width, property.Height), property.AbsolutePath); err != nil {
			log.Error("unable to save a file image",
				"src", src,
				"dest", property.AbsolutePath,
				"error", err.Error(),
			)
			return nil, err
		}
	}

	return versions, nil
}

// decode returns the image src once its extension, a format its versions are saved in, and its pixels are checked.
func decode(src string) (image.Image, error) {
	if _, err := encoder(src); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidImage, err)
	}

	if err := checkPixels(src); err != nil {
		return nil, err
	}

	return open(src)
}

// checkPixels returns ErrTooManyPixels if the image src declares more pixels than MaxPixels, ErrInvalidImage if its
// header can not be read, or an error if the file can not be opened.
func checkPixels(src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() {
		if err := f.Close(); err != nil {
			log.Error("unable to close a file image", "path", src, "error", err.Error())
		}
	}()

	config, _, err := image.DecodeConfig(f)
	if err != nil {
		return fmt.Errorf("%w: unable to read the header of the image: %w", ErrInvalidImage, err)
	}

	if int64(config.Width)*int64(config.Height) > MaxPixels {
		return fmt.Errorf("%w: %dx%d", ErrTooManyPixels, config.Width, config.Height)
	}

	return nil
}
