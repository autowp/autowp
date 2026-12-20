package integration

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/itemofday"
	"github.com/autowp/goautowp/internal/schema"
	pictureshttp "github.com/autowp/goautowp/internal/transport/http/pictures"
	yoomoneyhttp "github.com/autowp/goautowp/internal/transport/http/yoomoney"
	"github.com/stretchr/testify/require"
)

func TestYoomoneyWebhookInvalidLabel(t *testing.T) {
	t.Parallel()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	itemOfDayRepository := itemofday.NewRepository(goquDB)

	ctx := t.Context()

	yh, err := yoomoneyhttp.NewServer("0.99", "01234567890ABCDEF01234567890", itemOfDayRepository)
	require.NoError(t, err)

	err = yh.Handle(ctx, yoomoneyhttp.Webhook{
		NotificationType: "p2p-incoming",
		OperationID:      "1234567",
		Amount:           "300.00",
		WithdrawAmount:   "1.00",
		Currency:         "643",
		Datetime:         "2011-07-01T09:00:00.000+04:00",
		Sender:           "41001XXXXXXXX",
		Codepro:          "false",
		Label:            "YM.label.12345",
		SHA1Hash:         "a2ee4a9195f4a90e893cff4f62eeba0b662321f9",
		TestNotification: false,
		Unaccepted:       false,
	})

	require.ErrorContains(t, err, "label not matched by regular expression")
}

func TestYoomoneyWebhookHappyPath(t *testing.T) {
	t.Parallel()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	ctx := t.Context()
	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	itemOfDayRepository := itemofday.NewRepository(goquDB)
	itemOfDayRepository.SetMinPictures(0)

	yh, err := yoomoneyhttp.NewServer("0.99", "01234567890ABCDEF01234567890", itemOfDayRepository)
	require.NoError(t, err)

	dateStr := time.Now().UTC().Format(itemofday.YoomoneyLabelDateFormat)

	// prepare test data
	_, err = goquDB.Delete(schema.OfDayTable).
		Where(schema.OfDayTableDayDateCol.Eq(dateStr)).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)

	random := newFixtureRand()

	itemID := createItem(t, &pb.Item{
		Name:            fmt.Sprintf("item-of-day-%d", random.Int()),
		IsGroup:         true,
		ItemTypeId:      pb.ItemType_ITEM_TYPE_BRAND,
		Catname:         fmt.Sprintf("brand1-%d", random.Int()),
		Body:            "",
		ProducedExactly: false,
	})

	pictureID := addPicture(t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{
		ItemID: itemID,
	}, pb.PictureStatus_PICTURE_STATUS_ACCEPTED, token.AccessToken)

	eligible, err := itemOfDayRepository.IsComplies(ctx, itemID)
	require.NoError(t, err)
	require.True(t, eligible)
	require.Positive(t, pictureID)

	label := fmt.Sprintf("vod/%s/%d/0", dateStr, itemID)

	fields := yoomoneyhttp.Webhook{
		NotificationType: "p2p-incoming",
		OperationID:      strconv.Itoa(random.Int()),
		Amount:           "300.00",
		WithdrawAmount:   "1.00",
		Currency:         "643",
		Datetime:         "2011-07-01T09:00:00.000+04:00",
		Sender:           "41001XXXXXXXX",
		Codepro:          "false",
		Label:            label,
		TestNotification: false,
		Unaccepted:       false,
	}
	fields.SHA1Hash, err = yh.Hash(fields)
	require.NoError(t, err)

	test := fields
	test.TestNotification = true
	require.NoError(t, yh.Handle(ctx, test))
	exists, err := goquDB.From(schema.YooMoneyOperationTable).Select(schema.YooMoneyOperationIDCol).
		Where(schema.YooMoneyOperationIDCol.Eq(test.OperationID)).Executor().ScanValContext(ctx, new(string))
	require.NoError(t, err)
	require.False(t, exists)

	eligible, err = itemOfDayRepository.IsComplies(ctx, itemID)
	require.NoError(t, err)
	require.True(t, eligible)

	results := make(chan error, 2)

	for range 2 {
		go func() { results <- yh.Handle(ctx, fields) }()
	}

	for range 2 {
		require.NoError(t, <-results)
	}

	require.NoError(t, yh.Handle(ctx, fields))
	eligible, err = itemOfDayRepository.IsComplies(ctx, itemID)
	require.NoError(t, err)
	require.False(t, eligible)

	// Another verified payment for the occupied date is acknowledged once and kept for review.
	other := fields
	other.OperationID = strconv.Itoa(random.Int())
	other.Label = fmt.Sprintf("vod/%s/%d/0", dateStr, hierarchyGroup(t, "Paid conflict"))
	other.SHA1Hash, err = yh.Hash(other)
	require.NoError(t, err)
	require.NoError(t, yh.Handle(ctx, other))
	require.NoError(t, yh.Handle(ctx, other))

	var reason string

	found, err := goquDB.From(schema.YooMoneyOperationTable).
		Select(schema.YooMoneyOperationTable.Col(schema.YooMoneyReviewReasonColName)).
		Where(schema.YooMoneyOperationIDCol.Eq(other.OperationID)).ScanValContext(ctx, &reason)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, itemofday.ErrDateNotAvailable.Error(), reason)

	current, err := itemOfDayRepository.Current(ctx)
	require.NoError(t, err)
	require.Equal(t, itemID, current.ItemID)
}

func TestVehicleOfDayConcurrentSelection(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)

	repo := itemofday.NewRepository(db)
	repo.SetMinPictures(1)

	items, err := cnt.ItemsRepository(ctx)
	require.NoError(t, err)
	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	first, second := hierarchyGroup(t, "Daily A"), hierarchyGroup(t, "Daily B")
	_, err = items.CreateItemParent(ctx, second, first, schema.ItemParentTypeDefault, "daily")
	require.NoError(t, err)
	pictureID := addPicture(t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{ItemID: second},
		pb.PictureStatus_PICTURE_STATUS_ACCEPTED, token.AccessToken)
	cache, err := cnt.ItemOfDayCached(ctx)
	require.NoError(t, err)
	redis, err := cnt.Redis()
	require.NoError(t, err)

	key := fmt.Sprintf(featuredTestKey, first)
	require.NoError(t, redis.Set(ctx, key, "stale", time.Minute).Err())
	require.NoError(t, cache.FlushItemOfDayCacheByPictureID(ctx, pictureID))
	count, err := redis.Exists(ctx, key).Result()
	require.NoError(t, err)
	require.Zero(t, count)

	date := time.Now().UTC().AddDate(0, 0, 4)
	_, err = db.Delete(schema.OfDayTable).
		Where(schema.OfDayTableDayDateCol.Eq(date.Format(time.DateOnly))).
		Executor().
		ExecContext(ctx)
	require.NoError(t, err)

	type result struct {
		assigned bool
		err      error
	}

	start := make(chan struct{})
	results := make(chan result, 2)

	for _, id := range []int64{first, second} {
		ok, err := repo.IsComplies(ctx, id)
		require.NoError(t, err)
		require.True(t, ok)

		go func() {
			<-start

			assigned, err := repo.SetItemOfDay(ctx, date, id, 0)
			results <- result{assigned, err}
		}()
	}

	close(start)

	a, b := <-results, <-results
	require.NoError(t, a.err)
	require.NoError(t, b.err)
	require.NotEqual(t, a.assigned, b.assigned)
}
