package achievements

import (
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestInvalidUserID(t *testing.T) {
	t.Parallel()

	for _, id := range []int64{-1, 0} {
		_, err := NewServer(nil).GetUserAchievements(t.Context(), &pb.GetUserAchievementsRequest{UserId: id})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}
