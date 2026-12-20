package pictures

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/autowp/goautowp/internal/image/sampler"
	"github.com/dsoprea/go-exif/v3"
	exifcommon "github.com/dsoprea/go-exif/v3/common"
	heicexif "github.com/dsoprea/go-heic-exif-extractor/v2"
	jpegstructure "github.com/dsoprea/go-jpeg-image-structure/v2"
	pngstructure "github.com/dsoprea/go-png-image-structure/v2"
	riimage "github.com/dsoprea/go-utility/v2/image"
)

const (
	EXIFDateTimeOriginal  = 0x9003
	EXIFCopyright         = 0x8298
	EXIFDateTimeDigitized = 0x9004
	EXIFArtist            = 0x013B
)

type exifExtractedValues struct {
	copyrights   string
	artist       string
	dateTimeTake time.Time
	gpsInfo      *exif.GpsInfo
}

func extractFromEXIF(
	imageType string,
	handle io.ReadSeeker,
	size int64,
) (exifExtractedValues, error) {
	var parser riimage.MediaParser

	switch imageType {
	case sampler.GoFormatJPEG:
		parser = jpegstructure.NewJpegMediaParser()
	case sampler.GoFormatPNG:
		parser = pngstructure.NewPngMediaParser()
	case sampler.GoFormatAVIF:
		parser = heicexif.NewHeicExifMediaParser()
	}

	if parser == nil {
		return exifExtractedValues{}, nil
	}

	mc, err := parser.Parse(handle, int(size))
	if err != nil {
		return exifExtractedValues{}, fmt.Errorf("pictures.extractFromEXIF: Parse: %w", err)
	}

	rootIfd, _, err := mc.Exif()
	if err != nil {
		if errors.Is(err, exif.ErrNoExif) {
			return exifExtractedValues{}, nil
		}

		return exifExtractedValues{}, fmt.Errorf("pictures.extractFromEXIF: Exif: %w", err)
	}

	copyrights, err := exifText(rootIfd, EXIFCopyright)
	if err != nil {
		return exifExtractedValues{}, err
	}

	artist, err := exifText(rootIfd, EXIFArtist)
	if err != nil {
		return exifExtractedValues{}, err
	}

	dateTimeTake, err := exifCaptureTime(rootIfd)
	if err != nil {
		return exifExtractedValues{}, err
	}

	gi, err := exifGPS(rootIfd)
	if err != nil {
		return exifExtractedValues{}, err
	}

	return exifExtractedValues{
		copyrights:   strings.Join(copyrights, "\n"),
		artist:       strings.Join(artist, "\n"),
		dateTimeTake: dateTimeTake,
		gpsInfo:      gi,
	}, nil
}

func exifText(rootIfd *exif.Ifd, tagID uint16) ([]string, error) {
	entries, err := rootIfd.FindTagWithId(tagID)
	if err != nil && !errors.Is(err, exif.ErrTagNotFound) {
		return nil, fmt.Errorf("find EXIF tag: %w", err)
	}

	values := make([]string, 0)

	if err == nil {
		for _, line := range entries {
			phrase, err := line.FormatFirst()
			if err != nil {
				return nil, fmt.Errorf("format EXIF entry: %w", err)
			}

			values = append(values, phrase)
		}
	}

	return values, nil
}

func exifGPS(rootIfd *exif.Ifd) (*exif.GpsInfo, error) {
	gpsIfd, err := rootIfd.ChildWithIfdPath(exifcommon.IfdGpsInfoStandardIfdIdentity)
	if err != nil && !errors.Is(err, exif.ErrTagNotFound) {
		return nil, fmt.Errorf("find GPS directory: %w", err)
	}

	var gi *exif.GpsInfo
	if err == nil {
		gi, err = gpsIfd.GpsInfo()
		if err != nil && !errors.Is(err, exif.ErrNoGpsTags) {
			return nil, fmt.Errorf("read GPS information: %w", err)
		}

		if err != nil {
			gi = nil
		}
	}

	return gi, nil
}

func exifCaptureTime(rootIfd *exif.Ifd) (time.Time, error) {
	std, err := rootIfd.ChildWithIfdPath(exifcommon.IfdExifStandardIfdIdentity)
	if errors.Is(err, exif.ErrTagNotFound) {
		return time.Time{}, nil
	}

	if err != nil {
		return time.Time{}, fmt.Errorf("find EXIF directory: %w", err)
	}

	for _, tagID := range []uint16{EXIFDateTimeOriginal, EXIFDateTimeDigitized} {
		values, err := exifText(std, tagID)
		if err != nil {
			return time.Time{}, err
		}

		if len(values) > 0 {
			taken := parseCaptureTime(values[len(values)-1])
			if !taken.IsZero() {
				return taken, nil
			}
		}
	}

	return time.Time{}, nil
}

func parseCaptureTime(value string) time.Time {
	taken, err := time.Parse("2006:01:02 15:04:05", value)
	if err != nil {
		taken, err = time.Parse("2006:01:02 15:04:05Z", value)
		if err != nil {
			return time.Time{}
		}
	}

	return taken
}
