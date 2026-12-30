package pictures

import (
	"math"
	"slices"
	"strings"
	"time"

	"cloud.google.com/go/civil"
	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/validation"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func moderVote(value int32) (int8, *errdetails.BadRequest_FieldViolation) {
	switch value {
	case -1:
		return -1, nil
	case 1:
		return 1, nil
	default:
		return 0, &errdetails.BadRequest_FieldViolation{Field: "vote", Description: validation.NotInArray}
	}
}

type takenDate struct {
	year  int16
	month int8
	day   int8
}

func parseTakenDate(value *date.Date) (takenDate, error) {
	const maxYear = 9999

	year, month, day := value.GetYear(), value.GetMonth(), value.GetDay()
	if year < 0 || year > maxYear || month < 0 || month > int32(time.December) || day < 0 || day > 31 {
		return takenDate{}, status.Error(codes.InvalidArgument, "invalid taken_date")
	}
	// Zero components allow clearing the date and recording partial dates.
	// A leap year keeps February 29 valid when the year is unknown.
	if day > 0 {
		calendar := civil.Date{Year: int(year), Month: time.Month(month), Day: int(day)}
		if !calendar.IsValid() {
			return takenDate{}, status.Error(codes.InvalidArgument, "invalid taken_date")
		}
	}

	return takenDate{year: int16(year), month: int8(month), day: int8(day)}, nil
}

func validatePictureItemUpdate(in *pb.UpdatePictureItemRequest, paths []string) error {
	for _, path := range paths {
		switch path {
		case pictureCropField:
		case "perspective_id":
			values := in.GetPictureItem()
			if values.GetPerspectiveId() < 0 || in.GetExpectedPerspectiveId() < 0 ||
				values.GetType() != pb.PictureItemType_PICTURE_ITEM_CONTENT {
				return status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
			}
		default:
			return status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
		}
	}

	return nil
}

func pictureItemArea(values *pb.PictureCrop) (pictures.PictureItemArea, error) {
	left, top := values.GetLeft(), values.GetTop()

	width, height := values.GetWidth(), values.GetHeight()
	if left > math.MaxUint16 || top > math.MaxUint16 || width > math.MaxUint16 || height > math.MaxUint16 {
		return pictures.PictureItemArea{}, status.Error(codes.InvalidArgument, "crop coordinates exceed uint16 range")
	}

	return pictures.PictureItemArea{
		Left:   uint16(left),
		Top:    uint16(top),
		Width:  uint16(width),
		Height: uint16(height),
	}, nil
}

// The gateway reports leaf paths for JSON objects. Crops, coordinates and dates
// are written atomically, so a client must supply all components when using leaf paths.
func pictureUpdatePaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, status.Error(codes.InvalidArgument, "empty update mask")
	}

	result := make([]string, 0, len(paths))
	for _, path := range paths {
		root, _, nested := strings.Cut(path, ".")
		if nested {
			if err := validatePictureLeaf(paths, root, path); err != nil {
				return nil, err
			}
		}

		if !slices.Contains(result, root) {
			result = append(result, root)
		}
	}

	return result, nil
}

func validatePictureLeaf(paths []string, root, path string) error {
	var parts []string

	switch root {
	case pictureCropField:
		parts = []string{"crop.left", "crop.top", "crop.width", "crop.height"}
	case picturePointField:
		parts = []string{"point.latitude", "point.longitude"}
	case pictureTakenDateField:
		parts = []string{"taken_date.year", "taken_date.month", "taken_date.day"}
	}

	if !slices.Contains(parts, path) {
		return status.Errorf(codes.InvalidArgument, "unknown picture update path: %s", path)
	}

	for _, part := range parts {
		if !slices.Contains(paths, part) {
			return status.Errorf(codes.InvalidArgument, "missing %s in update mask", part)
		}
	}

	return nil
}
