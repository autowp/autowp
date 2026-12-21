package rating

import (
	"context"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRatingDetailValidation(t *testing.T) {
	t.Parallel()

	server := &Server{}

	ctx := t.Context()
	for _, id := range []int64{0, -1} {
		_, err := server.GetUserPicturesRatingBrands(ctx, &pb.UserRatingDetailsRequest{UserId: id})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	for _, ids := range [][]int64{{1, 0}, {-1}, {1, 1}, make([]int64, maxDetailUsers+1)} {
		_, err := server.GetUserRatingDetails(ctx, &pb.GetUserRatingDetailsRequest{
			Kind: pb.UserRatingKind_USER_RATING_KIND_PICTURES, UserIds: ids,
		})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	_, err := server.GetUserRatingDetails(ctx, nil)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestRatingDetailsPartialFailure(t *testing.T) {
	t.Parallel()

	in := &pb.GetUserRatingDetailsRequest{
		Kind: pb.UserRatingKind_USER_RATING_KIND_SPECS, Language: "de", UserIds: []int64{1, 2, 3},
	}
	result, err := collectUserRatingDetails(t.Context(), in, func(
		_ context.Context, kind pb.UserRatingKind, req *pb.UserRatingDetailsRequest,
	) (*pb.UserRatingDetail, error) {
		require.Equal(t, in.GetKind(), kind)
		require.Equal(t, in.GetLanguage(), req.GetLanguage())

		if req.GetUserId() == 2 {
			return nil, status.Error(codes.Internal, "load detail")
		}

		return &pb.UserRatingDetail{UserId: req.GetUserId()}, nil
	})
	require.NoError(t, err)
	require.Len(t, result.GetDetails(), 3)

	for i, detail := range result.GetDetails() {
		require.Equal(t, in.GetUserIds()[i], detail.GetUserId())
		require.Equal(t, detail.GetUserId() == 2, detail.GetFailed())
	}
}
