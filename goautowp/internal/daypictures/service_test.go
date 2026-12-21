package daypictures_test

import (
	"testing"
	"time"

	"cloud.google.com/go/civil"
	"github.com/autowp/goautowp/internal/daypictures"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestDayLookups(t *testing.T) {
	t.Parallel()
	db, pool, logger := testutil.NewPostgres(t, "../..")
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
		CREATE TEMP TABLE picture (LIKE public.picture INCLUDING DEFAULTS);
		INSERT INTO picture(id, identity, status, created_at, accept_datetime)
		VALUES (1, 'one', 'accepted', '2024-02-29 12:00Z', '2024-02-29 12:00Z');
	`)
	require.NoError(t, err)

	repo := pictures.NewRepository(pictures.RepositoryDependencies{DB: db})

	day := civil.Date{Year: 2024, Month: time.February, Day: 29}
	for _, column := range []string{schema.PictureTableCreatedAtColName, schema.PictureTableAcceptDatetimeColName} {
		for _, requested := range []civil.Date{day, day.AddDays(1)} {
			logger.Queries.Store(0)

			service, err := daypictures.New(repo, column, time.UTC, &query.PictureListOptions{}, requested)
			require.NoError(t, err)
			require.NoError(t, service.SetCurrentDateToLastIfEmptyDate(ctx))
			require.Equal(t, day, service.CurrentDate())
			count, err := service.CurrentDateCount(ctx)
			require.NoError(t, err)
			require.EqualValues(t, 1, count)

			_, err = service.PrevDate(ctx)
			require.NoError(t, err)
			_, err = service.NextDate(ctx)
			require.NoError(t, err)

			before := logger.Queries.Load()
			if requested == day {
				require.EqualValues(t, 3, before)
			}

			prev, err := service.PrevDateCount(ctx)
			require.NoError(t, err)
			require.Zero(t, prev)

			next, err := service.NextDateCount(ctx)
			require.NoError(t, err)
			require.Zero(t, next)
			require.Equal(t, before, logger.Queries.Load())
		}
	}
}
