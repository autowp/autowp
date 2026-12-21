package attrs

import (
	"context"
	"database/sql"
	"math"
	"math/rand"
	"strconv"
	"testing"
	"time"

	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/i18nbundle"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres" // enable postgres dialect
	"github.com/google/uuid"
	_ "github.com/lib/pq" // enable postgres driver
	"github.com/stretchr/testify/require"
)

func createRandomUser(t *testing.T, db *goqu.Database) int64 {
	t.Helper()

	random := rand.New(rand.NewSource(time.Now().UnixNano())) //nolint:gosec // Fixture data only.

	emailAddr := "test" + strconv.Itoa(random.Int()) + "@example.com"
	name := "ivan"

	var id int64

	success, err := db.Insert(schema.UserTable).
		Rows(goqu.Record{
			schema.UserTableSpecsWeightColName:    1.5,
			schema.UserTableLoginColName:          nil,
			schema.UserTableEmailColName:          emailAddr,
			schema.UserTablePasswordColName:       nil,
			schema.UserTableEmailToCheckColName:   nil,
			schema.UserTableHideEmailColName:      true,
			schema.UserTableEmailCheckCodeColName: nil,
			schema.UserTableNameColName:           name,
			schema.UserTableRegDateColName:        goqu.Func("NOW"),
			schema.UserTableLastOnlineColName:     goqu.Func("NOW"),
			schema.UserTableTimezoneColName:       "Europe/Moscow",
			schema.UserTableLastIPColName:         goqu.Func("INET", "127.0.0.1"),
			schema.UserTableLanguageColName:       schema.EnglishLanguageCode,
			schema.UserTableUUIDColName:           uuid.New().String(),
		}).
		Returning(schema.UserTableIDCol).
		Executor().ScanValContext(t.Context(), &id)
	require.NoError(t, err)
	require.True(t, success)

	return id
}

func createRepositoryWithCallback(
	t *testing.T,
	afterUserValueSet GrantSpec, afterUserValueChanged InvalidateVolume,
) (*Repository, *goqu.Database) {
	t.Helper()

	cfg := config.LoadConfig("../..")

	postgresDB, err := sql.Open("postgres", cfg.PostgresDSN)
	require.NoError(t, err)
	postgresDB.SetMaxOpenConns(2)
	t.Cleanup(func() { require.NoError(t, postgresDB.Close()) })

	goquDB := goqu.New("postgres", postgresDB)

	i18n, err := i18nbundle.New()
	require.NoError(t, err)

	textstorageRepository := textstorage.New(goquDB)
	imageStorage, err := storage.NewStorage(goquDB, cfg.ImageStorage)
	require.NoError(t, err)

	itemParentLanguageRepository := items.NewItemParentLanguageRepository(goquDB, cfg.ContentLanguages)
	itemsRepository := items.NewRepository(
		goquDB,
		0,
		itemParentLanguageRepository,
		textstorageRepository,
		imageStorage,
	)

	complianceRepository := compliance.NewRepository(goquDB, textstorageRepository)

	picturesRepository := pictures.NewRepository(pictures.RepositoryDependencies{
		DB:                    goquDB,
		ImageStorage:          imageStorage,
		TextStorageRepository: textstorageRepository,
		ItemsRepository:       itemsRepository,
		ComplianceRepository:  complianceRepository,
		RabbitMQ:              cfg.RabbitMQ,
		DuplicateFinderConfig: cfg.DuplicateFinder,
		AfterPictureAccepted:  func(context.Context) error { return nil },
	})

	repo := NewRepository(
		goquDB, i18n, itemsRepository, picturesRepository, imageStorage, afterUserValueSet, afterUserValueChanged,
	)

	return repo, goquDB
}

func createRepository(t *testing.T) *Repository {
	t.Helper()

	repo, _ := createRepositoryWithCallback(
		t,
		nil,
		nil,
	)

	return repo
}

func TestAttributes(t *testing.T) {
	t.Parallel()

	repo := createRepository(t)

	ctx := t.Context()

	_, err := repo.Attributes(ctx, nil)
	require.NoError(t, err)

	rows, err := repo.Attributes(ctx, &query.AttrsListOptions{ParentID: 95})
	require.NoError(t, err)
	require.NotEmpty(t, rows)
}

func TestSetUserValueCallsCallbackOnlyOnChange(t *testing.T) {
	t.Parallel()

	var calledWith []int64

	repo, db := createRepositoryWithCallback(
		t,
		func(_ context.Context, _ *goqu.TxDatabase, userID int64) (func(), error) {
			return func() { calledWith = append(calledWith, userID) }, nil
		},
		nil,
	)

	ctx := t.Context()
	userID := createRandomUser(t, db)

	// attribute id 4 is a seeded integer-type attribute, item id 1 a seeded item
	// (see dump.sql fixture data loaded for the test DB).
	const attributeID, itemID int64 = 4, 1

	_, err := repo.SetUserValue(ctx, userID, attributeID, itemID, Value{Valid: true, IntValue: 42})
	require.NoError(t, err)
	require.Equal(t, []int64{userID}, calledWith)

	// Resubmitting the exact same value must not fire the callback again.
	_, err = repo.SetUserValue(ctx, userID, attributeID, itemID, Value{Valid: true, IntValue: 42})
	require.NoError(t, err)
	require.Equal(t, []int64{userID}, calledWith)

	// A genuinely different value fires it again.
	_, err = repo.SetUserValue(ctx, userID, attributeID, itemID, Value{Valid: true, IntValue: 43})
	require.NoError(t, err)
	require.Equal(t, []int64{userID, userID}, calledWith)
}

func TestUserValueChangeInvalidatesSpecsVolume(t *testing.T) {
	t.Parallel()

	var calledWith []int64

	repo, db := createRepositoryWithCallback(
		t,
		nil,
		func(_ context.Context, _ *goqu.TxDatabase, userID int64) error {
			calledWith = append(calledWith, userID)

			return nil
		},
	)

	ctx := t.Context()
	userID := createRandomUser(t, db)

	// attribute id 4 is a seeded integer-type attribute, item id 1 a seeded item
	// (see dump.sql fixture data loaded for the test DB).
	const attributeID, itemID int64 = 4, 1

	_, err := repo.SetUserValue(ctx, userID, attributeID, itemID, Value{Valid: true, IntValue: 42})
	require.NoError(t, err)
	require.Equal(t, []int64{userID}, calledWith)

	// Resubmitting the exact same value must not fire the callback again.
	_, err = repo.SetUserValue(ctx, userID, attributeID, itemID, Value{Valid: true, IntValue: 42})
	require.NoError(t, err)
	require.Equal(t, []int64{userID}, calledWith)

	// A genuinely different value fires it again.
	_, err = repo.SetUserValue(ctx, userID, attributeID, itemID, Value{Valid: true, IntValue: 43})
	require.NoError(t, err)
	require.Equal(t, []int64{userID, userID}, calledWith)

	// Deleting the value fires it too.
	err = repo.DeleteUserValue(ctx, attributeID, itemID, userID)
	require.NoError(t, err)
	require.Equal(t, []int64{userID, userID, userID}, calledWith)
}

func TestAttributeTypes(t *testing.T) {
	t.Parallel()

	repo := createRepository(t)

	ctx := t.Context()

	_, err := repo.AttributeTypes(ctx)
	require.NoError(t, err)
}

func TestUnits(t *testing.T) {
	t.Parallel()

	repo := createRepository(t)

	ctx := t.Context()

	units, err := repo.Units(ctx)
	require.NoError(t, err)

	for i := 1; i < len(units); i++ {
		require.Less(t, units[i-1].ID, units[i].ID)
	}
}

func TestZones(t *testing.T) {
	t.Parallel()

	repo := createRepository(t)

	ctx := t.Context()

	_, err := repo.Zones(ctx)
	require.NoError(t, err)
}

func TestReplaceListValue(t *testing.T) {
	t.Parallel()
	repo, db := createRepositoryWithCallback(t, nil, nil)
	ctx := t.Context()
	uid := createRandomUser(t, db)

	const attr, item = 98, 1

	_, err := repo.SetUserValue(ctx, uid, attr, item, Value{Valid: true, IsEmpty: true})
	require.NoError(t, err)

	for _, tc := range []struct {
		input, want []int64
		changed     bool
	}{
		{[]int64{36, -1, 34, 28, 34}, []int64{28, 34, 36}, true},
		{[]int64{36, 28, 34}, []int64{28, 34, 36}, false},
		{[]int64{34, 36}, []int64{34, 36}, true},
	} {
		changed, err := repo.SetUserValue(ctx, uid, attr, item, Value{Valid: true, ListValue: tc.input})
		require.NoError(t, err)
		require.Equal(t, tc.changed, changed)

		stored, err := repo.UserValue(ctx, attr, item, uid)
		require.NoError(t, err)
		require.True(t, stored.Valid)
		require.False(t, stored.IsEmpty)
		require.Equal(t, tc.want, stored.ListValue)
	}
}

func TestUserValueRollback(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	notified := false
	repo, db := createRepositoryWithCallback(t, func(context.Context, *goqu.TxDatabase, int64) (func(), error) {
		return func() { notified = true }, nil
	}, nil)
	uid := createRandomUser(t, db)
	value := Value{Valid: true, IntValue: 88}
	_, err := repo.SetUserValues(ctx, uid, []UserValueChange{
		{AttributeID: 4, ItemID: 1, Value: value},
		{AttributeID: -1, ItemID: 1, Value: value},
	})
	require.ErrorIs(t, err, errAttributeNotFound)
	require.False(t, notified)

	stored, err := repo.UserValue(ctx, 4, 1, uid)
	require.NoError(t, err)
	require.False(t, stored.Valid)

	_, err = repo.SetUserValue(ctx, uid, 4, 1, value)
	require.NoError(t, err)
	require.True(t, notified)

	repo.afterUserValueChanged = func(context.Context, *goqu.TxDatabase, int64) error { return context.Canceled }
	require.ErrorIs(t, repo.DeleteUserValue(ctx, 4, 1, uid), context.Canceled)
	stored, err = repo.UserValue(ctx, 4, 1, uid)
	require.NoError(t, err)
	require.Equal(t, value.IntValue, stored.IntValue)
}

func TestBatchContributorWeights(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, db := createRepositoryWithCallback(t, nil, nil)
	uid := createRandomUser(t, db)
	item, err := repo.itemsRepository.CreateItem(
		ctx,
		schema.ItemRow{ItemTypeID: schema.ItemTableItemTypeIDVehicle},
		"Example",
		uid,
	)
	require.NoError(t, err)

	const attr = 4

	for _, id := range []int64{uid, createRandomUser(t, db), createRandomUser(t, db)} {
		v := int32(12)
		if id == uid {
			v = 99
		}

		_, err = repo.SetUserValue(ctx, id, attr, item, Value{Valid: true, IntValue: v})
		require.NoError(t, err)
	}

	attribute, err := repo.Attribute(ctx, attr)
	require.NoError(t, err)

	logger := &zoneBatchLogger{}
	db.Logger(logger)

	value, err := repo.calcAvgUserValue(ctx, attribute, item)
	require.NoError(t, err)
	require.EqualValues(t, 12, value.IntValue)
	require.EqualValues(t, 3, logger.count.Load())

	weight := func() float64 {
		var result float64

		_, err := db.From(schema.UserTable).Select(schema.UserTableSpecsWeightCol).
			Where(schema.UserTableIDCol.Eq(uid)).ScanValContext(ctx, &result)
		require.NoError(t, err)

		return result
	}
	require.Less(t, weight(), 1.5)
	require.NoError(t, repo.DeleteUserValue(ctx, attr, item, uid))
	require.InDelta(t, 1.5, weight(), 0.0001)
}

func TestValueTiesKeepFirst(t *testing.T) {
	t.Parallel()

	values := []ValueText{
		{Value: Value{Valid: true, Type: schema.AttrsAttributeTypeIDInteger, IntValue: 2}},
		{Value: Value{Valid: true, Type: schema.AttrsAttributeTypeIDInteger, IntValue: 1}},
	}
	require.Equal(t, values[0].Value, topValue(values, nil))
	require.Equal(t, values[0].Value, topValue(values, []float64{2, 2}))
}

func TestContributorsOrder(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	pool, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	_, err = pool.ExecContext(ctx, `
  CREATE TEMP TABLE attrs_user_values (item_id bigint,user_id bigint,attribute_id bigint);
  INSERT INTO attrs_user_values VALUES (1,9,1),(1,4,1),(1,7,1),(1,7,2),(2,9,1),(2,4,1);`)
	require.NoError(t, err)

	repo := &Repository{db: goqu.New("postgres", pool)}
	batch, err := repo.ContributorsBatch(ctx, []int64{2, 1})
	require.NoError(t, err)

	expected := []Contributor{{UserID: 7, Count: 2}, {UserID: 4, Count: 1}, {UserID: 9, Count: 1}}
	require.Equal(t, expected, batch[1])
	require.Equal(t, expected[1:], batch[2])

	for _, id := range []int64{1, 2} {
		rows, err := repo.Contributors(ctx, id)
		require.NoError(t, err)
		require.Equal(t, batch[id], rows)
	}
}

func TestValuesPaginatedWithEqualUpdateDates(t *testing.T) {
	t.Parallel()

	pool, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })

	ctx := t.Context()
	_, err = pool.ExecContext(ctx, `CREATE TEMP TABLE attrs_values (
		item_id bigint, attribute_id bigint, update_date timestamp DEFAULT CURRENT_TIMESTAMP
	);
	INSERT INTO attrs_values (item_id, attribute_id) VALUES (2,2), (1,3), (2,1), (1,2);`)
	require.NoError(t, err)

	repository := &Repository{db: goqu.New("postgres", pool)}
	first, _, err := repository.ValuesPaginated(ctx, query.AttrsValueListOptions{}, ValuesOrderByUpdateDate, 1, 2)
	require.NoError(t, err)
	second, _, err := repository.ValuesPaginated(ctx, query.AttrsValueListOptions{}, ValuesOrderByUpdateDate, 2, 2)
	require.NoError(t, err)
	require.Equal(t, []schema.AttrsValueRow{{ItemID: 1, AttributeID: 2}, {ItemID: 1, AttributeID: 3}}, first)
	require.Equal(t, []schema.AttrsValueRow{{ItemID: 2, AttributeID: 1}, {ItemID: 2, AttributeID: 2}}, second)
}

func TestAttributeCollectionOrder(t *testing.T) {
	t.Parallel()
	repo, db := createRepositoryWithCallback(t, nil, nil)

	var want []int64

	err := db.From(schema.AttrsAttributesTable).Select(schema.AttrsAttributesTableIDCol).
		Order(schema.AttrsAttributesTablePositionCol.Asc(), schema.AttrsAttributesTableIDCol.Asc()).
		ScanValsContext(t.Context(), &want)
	require.NoError(t, err)
	require.NotEmpty(t, want)
	rows, err := repo.Attributes(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, rows, len(want))

	for i, row := range rows {
		require.Equal(t, want[i], row.ID)
	}
}

func TestConcurrentZoneAttributes(t *testing.T) {
	t.Parallel()

	repo := createRepository(t)
	for zoneID := int64(1); zoneID <= 16; zoneID++ {
		t.Run(strconv.FormatInt(zoneID, 10), func(t *testing.T) {
			t.Parallel()

			for range 20 {
				rows, err := repo.Attributes(t.Context(), &query.AttrsListOptions{ZoneID: zoneID})
				require.NoError(t, err)
				collection, err := repo.attributeCollection(t.Context(), zoneID)
				require.NoError(t, err)
				require.Len(t, rows, len(collection.list))
				_ = collection.recursive(0, 0)
			}
		})
	}
}

func TestMissingScalarValues(t *testing.T) {
	t.Parallel()
	repo := createRepository(t)

	const missingID = int64(math.MaxInt64)

	ids := []int64{
		schema.LengthAttr,
		schema.TurningDiameterAttr,
		schema.FrontSuspensionTypeAttr,
		schema.SpeedLimiterAttr,
	}

	for _, id := range ids {
		value, err := repo.ActualValue(t.Context(), id, missingID)
		require.NoError(t, err)
		require.False(t, value.Valid)
		require.False(t, value.IsEmpty)

		value, err = repo.UserValue(t.Context(), id, missingID, missingID)
		require.NoError(t, err)
		require.False(t, value.Valid)
		require.False(t, value.IsEmpty)

		values, err := repo.UserValues(t.Context(), []schema.AttrsUserValueRow{
			{AttributeID: id, ItemID: missingID, UserID: missingID},
		}, "en", false)
		require.NoError(t, err)
		require.Len(t, values, 1)
		require.False(t, values[0].Value.Valid)
		require.False(t, values[0].Value.IsEmpty)
	}
}

func TestSpecificationsEmptySelection(t *testing.T) {
	t.Parallel()

	// An empty selection must render without consulting any repository.
	table, err := (&Repository{}).Specifications(t.Context(), []int64{}, 1, "en")
	require.NoError(t, err)
	require.Empty(t, table.Items)
	_, err = table.Render()
	require.NoError(t, err)
}

func TestChartAveragesEachCarOnce(t *testing.T) {
	t.Parallel()

	pool, err := sql.Open("postgres", config.LoadConfig("../..").PostgresDSN)
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	ctx := t.Context()
	_, err = pool.ExecContext(ctx, `CREATE TEMP TABLE spec (id int, parent_id int, name text, short_name text);
 INSERT INTO spec VALUES (1,NULL,'NA','NA'),(29,NULL,'World','W'),(30,1,'Child','C'),(31,30,'Grandchild','G');
 CREATE TEMP TABLE item (id bigint, begin_order_cache date, spec_id int);
 CREATE TEMP TABLE item_vehicle_type (item_id bigint, vehicle_type_id bigint);
 CREATE TEMP TABLE vehicle_type_parent (id bigint, parent_id bigint);
 CREATE TEMP TABLE attrs_values_int (item_id bigint, attribute_id bigint, value int);
 INSERT INTO item_vehicle_type VALUES (1, 41), (1, 42), (2, 41), (3, 43);
 INSERT INTO item VALUES (1,'2001-01-01',1),(2,'2001-01-01',31),(3,'2001-01-01',30);
 `)
	require.NoError(t, err)
	_, err = pool.ExecContext(ctx, "INSERT INTO vehicle_type_parent VALUES (41,$1),(42,$1)", schema.VehicleTypeCarID)
	require.NoError(t, err)
	_, err = pool.ExecContext(
		ctx,
		"INSERT INTO attrs_values_int VALUES (1,$1,100),(2,$1,200),(3,$1,900)",
		schema.LengthAttr,
	)
	require.NoError(t, err)

	db := goqu.New("postgres", pool)
	repo := &Repository{db: db, itemsRepository: items.NewRepository(db, 0, nil, nil, nil)}
	data, err := repo.ChartData(ctx, schema.LengthAttr)
	require.NoError(t, err)
	require.NotEmpty(t, data)
	require.EqualValues(t, 150, data[0].Pairs[2001].IntValue)
}
