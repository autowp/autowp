package pictures

import (
	"math"
	"time"

	"cloud.google.com/go/civil"
	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/pictures"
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

func pictureItemArea(values *pb.PictureItem) (pictures.PictureItemArea, error) {
	left, top := values.GetCropLeft(), values.GetCropTop()

	width, height := values.GetCropWidth(), values.GetCropHeight()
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
