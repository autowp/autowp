package mosts

import (
	"testing"

	"github.com/autowp/goautowp/internal/attrs"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestRatingBatches(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db, pool, logger := testutil.NewPostgres(t, "../..")
	_, err := pool.ExecContext(ctx, `
 CREATE TEMP TABLE item AS SELECT generate_series(1, 7) AS id;
 CREATE TEMP TABLE attrs_values_int (LIKE public.attrs_values_int);
 CREATE TEMP TABLE attrs_values_float (LIKE public.attrs_values_float);
 `)
	require.NoError(t, err)

	// Only the front axle is known for #2. Its tyre is 0.5 mm larger than #1's.
	_, err = pool.ExecContext(ctx, `
 INSERT INTO attrs_values_int (item_id, attribute_id, value)
 SELECT id, $1, CASE WHEN id = 2 THEN 205 ELSE 225 END FROM item
 UNION ALL SELECT id, $2::integer, CASE WHEN id = 2 THEN 55 ELSE 50 END FROM item
 UNION ALL SELECT 3, $3::integer, 155
 UNION ALL SELECT 3, $4::integer, 50
 `,
		schema.FrontWheelTyreWidthAttr, schema.FrontWheelTyreSeriesAttr,
		schema.RearWheelTyreWidthAttr, schema.RearWheelTyreSeriesAttr,
	)
	require.NoError(t, err)

	_, err = pool.ExecContext(ctx, `
 INSERT INTO attrs_values_float (item_id, attribute_id, value)
 SELECT id, $1::integer, 16 FROM item
 UNION ALL SELECT 3, $2::integer, 16
 UNION ALL SELECT id, $3::integer, 320 FROM item
 UNION ALL SELECT id, $4::integer, 30 FROM item
 UNION ALL SELECT id, $5::integer, 280 FROM item
 UNION ALL SELECT 1, $6::integer, 20
 UNION ALL SELECT id, $7::integer, 5 FROM item
 UNION ALL SELECT id, $8::integer, 200 FROM item
 `,
		schema.FrontWheelRadiusAttr, schema.RearWheelRadiusAttr,
		schema.FrontBrakesDiameterAttr, schema.FrontBrakesThicknessAttr,
		schema.RearBrakesDiameterAttr, schema.RearBrakesThicknessAttr,
		schema.AccelerationTo100KmhAttr, schema.MaxSpeedAttr,
	)
	require.NoError(t, err)

	bundle, err := i18nbundle.New()
	require.NoError(t, err)

	repository := attrs.NewRepository(db, bundle, nil, nil, nil, nil, nil)
	_, err = repository.Attribute(ctx, schema.MaxSpeedAttr)
	require.NoError(t, err)

	for _, tc := range []struct {
		name    string
		first   int64
		queries int64
	}{
		{"bigwheel", 2, 3}, {"smallwheel", 3, 3}, {"bigbrakes", 1, 2}, {"dynamic", 1, 2}, {"fastest", 1, 2},
	} {
		for _, limit := range []uint32{1, 7} {
			logger.Queries.Store(0)

			data, err := ratingAdapter(
				t,
				tc.name,
			).Items(ctx, db, repository, &query.ItemListOptions{Limit: limit}, "en")
			require.NoError(t, err, tc.name)
			require.Len(t, data.Cars, int(limit), tc.name)
			require.Equal(t, tc.first, data.Cars[0].ItemID, tc.name)
			require.Equal(t, tc.queries, logger.Queries.Load(), tc.name)

			if tc.name == "bigbrakes" && limit == 7 {
				const front = `320 × 30 <span class="unit">mm</span>`
				require.Equal(t, front+`<br />280 × 20 <span class="unit">mm</span>`, data.Cars[0].ValueHTML)
				require.Equal(t, front, data.Cars[1].ValueHTML)
			}
		}
	}
}

func ratingAdapter(t *testing.T, name string) Adapter {
	t.Helper()

	for _, rating := range ratings {
		if rating.CatName == name {
			return rating.Adapter
		}
	}

	t.Fatalf("unknown rating %s", name)

	return nil
}
