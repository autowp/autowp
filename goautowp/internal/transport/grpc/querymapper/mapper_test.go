package querymapper_test

import (
	"testing"
	"time"

	"cloud.google.com/go/civil"
	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/transport/grpc/querymapper"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/type/date"
)

func TestPictureDates(t *testing.T) {
	t.Parallel()

	for _, value := range []*date.Date{nil, {}, {Year: 2024, Month: 2, Day: 29}} {
		options, err := querymapper.PictureListOptionsFromProto(&pb.PictureListOptions{
			CreateDate: value, AcceptDate: value, AddedFrom: value,
		})
		require.NoError(t, err)

		var want *civil.Date
		if value.GetYear() != 0 {
			want = &civil.Date{Year: 2024, Month: time.February, Day: 29}
		}

		require.Equal(t, want, options.CreatedAt)
		require.Equal(t, want, options.AcceptDate)
		require.Equal(t, want, options.AddedFrom)
	}
}
