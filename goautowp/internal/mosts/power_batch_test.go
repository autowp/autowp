package mosts_test

import (
	"testing"

	"github.com/autowp/goautowp/internal/attrs"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/mosts"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestPowerTiesAndBatchSize(t *testing.T) {
	t.Parallel()

	db, pool, logger := testutil.NewPostgres(t, "../..")
	ctx := t.Context()
	_, err := pool.ExecContext(ctx, `
		CREATE TEMP TABLE item AS SELECT generate_series(8, 1, -1) AS id;
		CREATE TEMP TABLE attrs_values_int (LIKE public.attrs_values_int);
		CREATE TEMP TABLE attrs_values_list (LIKE public.attrs_values_list);
	`)
	require.NoError(t, err)

	_, err = pool.ExecContext(ctx, `
		INSERT INTO attrs_values_int (item_id, attribute_id, value)
		SELECT id, $1, 1200 FROM item
	`, schema.EnginePowerAttr)
	require.NoError(t, err)

	bundle, err := i18nbundle.New()
	require.NoError(t, err)

	repository := attrs.NewRepository(db, bundle, nil, nil, nil, nil, nil)
	power := mosts.Power{
		PowerAttribute:            schema.EnginePowerAttr,
		TurboAttribute:            schema.EngineTurboAttr,
		VolumeAttribute:           schema.EngineVolumeAttr,
		CylindersLayoutAttribute:  schema.EngineConfigurationCylindersLayoutAttr,
		CylindersCountAttribute:   schema.EngineConfigurationCylindersCountAttr,
		ValvePerCylinderAttribute: schema.EngineConfigurationValvesCountAttr,
	}

	_, err = repository.Attribute(ctx, schema.EnginePowerAttr)
	require.NoError(t, err)

	for _, limit := range []uint32{1, 7} {
		logger.Queries.Store(0)

		result, err := power.Items(ctx, db, repository, &query.ItemListOptions{Limit: limit}, "en")
		require.NoError(t, err)
		require.EqualValues(t, 3, logger.Queries.Load(), "ranking, integers and lists")
		require.Len(t, result.Cars, int(limit))

		for index, car := range result.Cars {
			require.EqualValues(t, index+1, car.ItemID)
			require.Equal(t, `1,200 <span class="unit">hp</span>`, car.ValueHTML)
		}
	}
}
