package integration

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/emptypb"
)

var errGridIsEmpty = errors.New("grid is empty")

func assertGridNotEmpty(grid []*pb.PulseGrid) error {
	for _, lines := range grid {
		for _, y := range lines.GetLine() {
			if y > 0 {
				return nil
			}
		}
	}

	return errGridIsEmpty
}

func TestStatisticsPulse(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	ctxTimeout, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	statisticsClient := pb.NewStatisticsClient(conn)

	cfg := cnt.Config()

	db, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	kc := cnt.Keycloak()
	token, err := kc.Login(
		ctxTimeout,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, token)

	usersClient := pb.NewUsersClient(conn)
	user, err := usersClient.Me(
		metadata.AppendToOutgoingContext(
			ctxTimeout,
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.MeRequest{},
	)
	require.NoError(t, err)

	_, err = db.Insert(schema.LogEventTable).
		Cols(schema.LogEventTableDescriptionColName, schema.LogEventTableUserIDColName,
			schema.LogEventTableCreatedAtColName).
		Vals(
			goqu.Vals{"Description", user.GetId(), goqu.Func("NOW")},
		).Executor().ExecContext(ctx)
	require.NoError(t, err)

	r1, err := statisticsClient.GetPulse(ctxTimeout, &pb.PulseRequest{})
	require.NoError(t, err)

	_, err = statisticsClient.GetPulse(ctxTimeout, &pb.PulseRequest{
		Period: pb.PulseRequest_DEFAULT,
	})
	require.NoError(t, err)

	require.NoError(t, assertGridNotEmpty(r1.GetGrid()))

	r1, err = statisticsClient.GetPulse(ctxTimeout, &pb.PulseRequest{
		Period: pb.PulseRequest_MONTH,
	})
	require.NoError(t, err)

	require.NoError(t, assertGridNotEmpty(r1.GetGrid()))

	r1, err = statisticsClient.GetPulse(ctxTimeout, &pb.PulseRequest{
		Period: pb.PulseRequest_YEAR,
	})
	require.NoError(t, err)

	require.NoError(t, assertGridNotEmpty(r1.GetGrid()))
}

func TestPulseJSON(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	for period, points := range map[string]int{"DEFAULT": 24, "MONTH": 30, "YEAR": 12} {
		res := httptest.NewRecorder()
		url := "/api/v3/statistics/pulse?period=" + period
		router.ServeHTTP(res, httptest.NewRequestWithContext(ctx, http.MethodGet, url, nil))
		require.Equal(t, http.StatusOK, res.Code, period)

		var pulse pb.PulseResponse
		require.NoError(t, protojson.Unmarshal(res.Body.Bytes(), &pulse))
		require.Len(t, pulse.GetLabels(), points, period)
	}
}

func TestAboutData(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	statisticsClient := pb.NewStatisticsClient(conn)

	stats, err := statisticsClient.GetAboutData(ctx, &emptypb.Empty{})
	require.NoError(t, err)

	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v3/project", nil))
	require.Equal(t, http.StatusOK, res.Code)

	var project pb.AboutDataResponse
	require.NoError(t, protojson.Unmarshal(res.Body.Bytes(), &project))
	require.Equal(t, stats.GetDeveloper(), project.GetDeveloper())
}

func BenchmarkAboutData(b *testing.B) {
	ctx := b.Context()

	statisticsClient := pb.NewStatisticsClient(conn)

	for range b.N {
		_, err := statisticsClient.GetAboutData(ctx, &emptypb.Empty{})
		require.NoError(b, err)
	}
}
