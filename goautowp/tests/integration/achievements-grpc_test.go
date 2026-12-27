package integration

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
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

func TestUserAchievementsJSON(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	get := func(id int64) *httptest.ResponseRecorder {
		path := fmt.Sprintf("/api/v3/users/%d/achievements", id)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))

		return res
	}

	require.Equal(t, http.StatusBadRequest, get(0).Code)
	require.Equal(t, http.StatusBadRequest, get(-1).Code)
	require.Equal(t, http.StatusNotFound, get(math.MaxInt64).Code)

	_, id := registerRandomUser(t)
	empty := get(id)
	require.Equal(t, http.StatusOK, empty.Code)
	require.JSONEq(t, `{"items":[],"progress":[]}`, empty.Body.String())

	repo, err := cnt.AchievementsRepository(ctx)
	require.NoError(t, err)

	_, err = repo.Grant(ctx, id, schema.AchievementIDPicturesContributor)
	require.NoError(t, err)
	require.NoError(t, repo.GrantCommentPosted(ctx, id))

	want, err := pb.NewAchievementsClient(conn).GetUserAchievements(ctx, &pb.GetUserAchievementsRequest{UserId: id})
	require.NoError(t, err)
	require.Len(t, want.GetItems(), 1)
	require.Len(t, want.GetProgress(), 1)

	body, err := protojson.Marshal(want)
	require.NoError(t, err)

	got := get(id)
	require.Equal(t, http.StatusOK, got.Code)
	require.JSONEq(t, string(body), got.Body.String())
}
