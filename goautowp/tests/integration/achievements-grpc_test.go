package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestAchievementsServiceRegistration(t *testing.T) {
	t.Parallel()

	client := pb.NewAchievementsClient(conn)
	_, err := client.GetUserAchievements(t.Context(), &pb.GetUserAchievementsRequest{})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	stats, err := client.GetAchievementStats(t.Context(), &emptypb.Empty{})
	require.NoError(t, err)
	require.NotNil(t, stats)
}

func TestAchievementStatsJSON(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v3/achievements/statistics", nil))
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Header().Get("Content-Type"), "application/json")

	var stats struct {
		Items []struct {
			Code       string `json:"code"`
			UsersCount string `json:"usersCount"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &stats))
	require.NotNil(t, stats.Items)

	for _, item := range stats.Items {
		require.NotEmpty(t, item.Code)
		require.Regexp(t, "^(0|[1-9][0-9]*)$", item.UsersCount)
	}
}
