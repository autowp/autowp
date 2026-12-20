package integration

import (
	"fmt"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/schema"
	pictureshttp "github.com/autowp/goautowp/internal/transport/http/pictures"
	"github.com/stretchr/testify/require"
)

func TestDuplicateFinder(t *testing.T) {
	t.Parallel()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	cfg := cnt.Config()
	ctx := t.Context()
	kc := cnt.Keycloak()

	df, err := cnt.DuplicateFinder(ctx)
	require.NoError(t, err)

	// admin
	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	random := newFixtureRand()
	itemID := createItem(t, &pb.Item{
		Name:       fmt.Sprintf("vehicle-%d", random.Int()),
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	id1 := addPicture(t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{ItemID: itemID},
		pb.PictureStatus_PICTURE_STATUS_INBOX, adminToken.AccessToken)
	err = df.Index(ctx, id1)
	require.NoError(t, err)

	id2 := addPicture(t, "../testdata/images/test.jpg", pictureshttp.PicturePostForm{ItemID: itemID},
		pb.PictureStatus_PICTURE_STATUS_INBOX, adminToken.AccessToken)
	err = df.Index(ctx, id2)
	require.NoError(t, err)

	var distance int

	success, err := goquDB.Select(schema.DfDistanceTableDistanceCol).
		From(schema.DfDistanceTable).
		Where(
			schema.DfDistanceTableSrcPictureIDCol.Eq(id1),
			schema.DfDistanceTableDstPictureIDCol.Eq(id2),
		).
		ScanValContext(ctx, &distance)
	require.NoError(t, err)
	require.True(t, success)
	require.Zero(t, distance)
}
