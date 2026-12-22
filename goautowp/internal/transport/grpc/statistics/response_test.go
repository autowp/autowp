package statistics

import (
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestAboutDataReportsActualCounts(t *testing.T) {
	t.Parallel()
	server, pool, _ := newTestServer(t)
	_, err := pool.ExecContext(t.Context(), `
		INSERT INTO item SELECT i, 1 FROM generate_series(1, 1501) i;
		INSERT INTO item VALUES (1502, 2);
		INSERT INTO picture SELECT 1024, 'accepted' FROM generate_series(1, 15600);
		INSERT INTO picture VALUES (1024, 'inbox');
		INSERT INTO comment_message SELECT false FROM generate_series(1, 1600);`)
	require.NoError(t, err)
	result, err := server.GetAboutData(t.Context(), &emptypb.Empty{})
	require.NoError(t, err)
	require.EqualValues(t, 1501, result.GetTotalItems())
	require.EqualValues(t, 15600, result.GetTotalPictures())
	require.EqualValues(t, 1600, result.GetTotalComments())
}

func TestPulseWindow(t *testing.T) {
	t.Parallel()

	now := time.Date(2024, time.March, 31, 17, 45, 0, 0, time.UTC)
	for _, test := range []struct {
		period      pb.PulseRequest_Period
		size        int
		first, last string
	}{
		{pb.PulseRequest_DEFAULT, 24, "2024-03-30 18", "2024-03-31 17"},
		{pb.PulseRequest_MONTH, 30, "2024-03-02", "2024-03-31"},
		{pb.PulseRequest_YEAR, 12, "2023-04", "2024-03"},
	} {
		window := pulseWindowAt(now, test.period)
		require.Len(t, window.labels, test.size)
		require.Equal(t, test.first, window.labels[0])
		require.Equal(t, test.last, window.labels[test.size-1])
	}
}

func TestPulseConcurrentRequests(t *testing.T) {
	t.Parallel()
	server, pool, _ := newTestServer(t)
	_, err := pool.ExecContext(t.Context(), `
		SET TIME ZONE 'Asia/Tokyo';
		INSERT INTO users (id,deleted) SELECT i, false FROM generate_series(1, 13) i;
		INSERT INTO log_event SELECT id, now() FROM users;
		INSERT INTO log_event VALUES (13, now());`)
	require.NoError(t, err)

	for range 8 {
		t.Run("request", func(t *testing.T) {
			t.Parallel()
			res, err := server.GetPulse(t.Context(), &pb.PulseRequest{Period: pb.PulseRequest_YEAR})
			require.NoError(t, err)
			require.Len(t, res.GetGrid(), 11)
			require.Len(t, res.GetLegend(), 11)

			for index, id := range []int64{13, 1, 2, 3, 4, 5, 6, 7, 8, 9, 0} {
				line := res.GetGrid()[index]
				require.Equal(t, id, line.GetUserId())
				require.Equal(t, id, res.GetLegend()[index].GetUserId())
				require.Equal(t, line.GetColor(), res.GetLegend()[index].GetColor())

				if id != 0 {
					require.Equal(t, colors[index], line.GetColor())
				}
			}

			require.InDelta(t, 3, res.GetGrid()[10].GetLine()[11], 0.001)
			require.InDelta(t, 2, res.GetGrid()[0].GetLine()[11], 0.001)
		})
	}
}
