package integration

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

const (
	floatAttributeID        = schema.TurningDiameterAttr
	intAttributeID          = schema.LengthAttr
	stringAttributeID       = schema.FrontSuspensionTypeAttr
	boolAttributeID         = schema.SpeedLimiterAttr
	listAttributeID         = schema.EnginePlacementPlacementAttr
	treeAttributeID         = schema.FuelSupplySystemAttr
	treeMultipleAttributeID = schema.FuelTypeAttr
)

const (
	floatEmptyAttributeID  = schema.EngineCylinderDiameter
	intEmptyAttributeID    = schema.WidthAttr
	stringEmptyAttributeID = schema.RearSuspensionType
	boolEmptyAttributeID   = schema.ABSAttr
	listEmptyAttributeID   = schema.EnginePlacementOrientationAttr
	treeEmptyAttributeID   = schema.DriveUnitAttr
)

func TestGetUnits(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := pb.NewAttrsClient(conn)

	_, err := client.GetUnits(
		ctx,
		&emptypb.Empty{},
	)
	require.NoError(t, err)
}

func TestGetZones(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewAttrsClient(conn)

	_, err := client.GetZones(ctx, &emptypb.Empty{})
	require.NoError(t, err)
}

func TestGetAttributeTypes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewAttrsClient(conn)

	_, err := client.GetAttributeTypes(ctx, &emptypb.Empty{})
	require.NoError(t, err)
}

func TestGetAttributes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()

	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	ctx = metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	all, err := client.ListAttributes(ctx, &pb.ListAttributesRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, all.GetItems())

	zone, err := client.ListAttributes(ctx, &pb.ListAttributesRequest{ZoneId: 1})
	require.NoError(t, err)
	require.NotEmpty(t, zone.GetItems())

	membership, err := client.GetZoneAttributes(ctx, &pb.AttrZoneAttributesRequest{ZoneId: 1})
	require.NoError(t, err)
	require.Len(t, membership.GetItems(), len(zone.GetItems()))

	for i, attribute := range zone.GetItems() {
		require.Equal(t, attribute.GetId(), membership.GetItems()[i].GetAttributeId())
	}

	for _, request := range []*pb.ListAttributesRequest{{ZoneId: -1}, {ParentId: -1}} {
		_, err := client.ListAttributes(ctx, request)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestGetZoneAttributes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewAttrsClient(conn)

	_, err := client.GetZoneAttributes(ctx, &pb.AttrZoneAttributesRequest{ZoneId: 1})
	require.NoError(t, err)
	_, err = client.GetZoneAttributes(ctx, &pb.AttrZoneAttributesRequest{ZoneId: 2147483647})
	require.Equal(t, codes.NotFound, status.Code(err))
}

func TestGetListOptions(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()

	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	ctx = metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	options, err := client.GetListOptions(ctx, &pb.AttrListOptionsRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, options.GetItems())

	id := options.GetItems()[0].GetAttributeId()
	filtered, err := client.GetListOptions(ctx, &pb.AttrListOptionsRequest{AttributeId: id})
	require.NoError(t, err)
	require.NotEmpty(t, filtered.GetItems())

	for _, option := range filtered.GetItems() {
		require.Equal(t, id, option.GetAttributeId())
	}

	_, err = client.GetListOptions(ctx, &pb.AttrListOptionsRequest{AttributeId: -1})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func requireUserValues(t *testing.T, userValues *pb.AttrUserValuesResponse) {
	t.Helper()

	var (
		floatFound        bool
		intFound          bool
		stringFound       bool
		boolFound         bool
		listFound         bool
		treeFound         bool
		treeMultipleFound bool
	)

	require.NotEmpty(t, userValues.GetItems())

	for _, val := range userValues.GetItems() { //nolint:dupl // Check both attribute result sets independently.
		require.True(t, val.GetValue().GetValid())
		require.False(t, val.GetValue().GetIsEmpty())

		switch val.GetAttributeId() {
		case floatAttributeID:
			floatFound = true

			require.InDelta(t, 7.091, val.GetValue().GetFloatValue(), 0.01)
			require.Equal(t, "7.1", val.GetValueText())
		case intAttributeID:
			intFound = true

			require.Equal(t, int32(6), val.GetValue().GetIntValue())
		case stringAttributeID:
			stringFound = true

			require.Equal(t, "test", val.GetValue().GetStringValue())
		case boolAttributeID:
			boolFound = true

			require.True(t, val.GetValue().GetBoolValue())
		case listAttributeID:
			listFound = true

			require.Equal(t, []int64{1}, val.GetValue().GetListValue())
		case treeAttributeID:
			treeFound = true

			require.Equal(t, []int64{25}, val.GetValue().GetListValue())
		case treeMultipleAttributeID:
			treeMultipleFound = true

			require.Equal(t, []int64{28, 29}, val.GetValue().GetListValue())
		}
	}

	require.True(t, floatFound)
	require.True(t, intFound)
	require.True(t, stringFound)
	require.True(t, boolFound)
	require.True(t, listFound)
	require.True(t, treeFound)
	require.True(t, treeMultipleFound)
}

func requireValues(t *testing.T, values *pb.AttrValuesResponse) {
	t.Helper()

	require.NotEmpty(t, values.GetItems())

	var (
		floatFound        bool
		intFound          bool
		stringFound       bool
		boolFound         bool
		listFound         bool
		treeFound         bool
		treeMultipleFound bool
	)

	for _, val := range values.GetItems() { //nolint:dupl // Check both attribute result sets independently.
		require.True(t, val.GetValue().GetValid())
		require.False(t, val.GetValue().GetIsEmpty())

		switch val.GetAttributeId() {
		case floatAttributeID:
			floatFound = true

			require.InDelta(t, 7.091, val.GetValue().GetFloatValue(), 0.01)
			require.Equal(t, "7.1", val.GetValueText())
		case intAttributeID:
			intFound = true

			require.Equal(t, int32(6), val.GetValue().GetIntValue())
		case stringAttributeID:
			stringFound = true

			require.Equal(t, "test", val.GetValue().GetStringValue())
		case boolAttributeID:
			boolFound = true

			require.True(t, val.GetValue().GetBoolValue())
		case listAttributeID:
			listFound = true

			require.Equal(t, []int64{1}, val.GetValue().GetListValue())
		case treeAttributeID:
			treeFound = true

			require.Equal(t, []int64{25}, val.GetValue().GetListValue())
		case treeMultipleAttributeID:
			treeMultipleFound = true

			require.Equal(t, []int64{28, 29}, val.GetValue().GetListValue())
		}
	}

	require.True(t, floatFound)
	require.True(t, intFound)
	require.True(t, stringFound)
	require.True(t, boolFound)
	require.True(t, listFound)
	require.True(t, treeFound)
	require.True(t, treeMultipleFound)
}

func TestGetValues(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	authCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	_, err = client.GetValues(authCtx, &pb.AttrValuesRequest{})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = client.GetValues(authCtx, &pb.AttrValuesRequest{ZoneId: math.MaxInt64})
	require.NoError(t, err)

	itemID := createItem(t, &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "TestGetValues",
	})

	values, err := client.GetValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrValuesRequest{
			ItemId:   itemID,
			Language: schema.EnglishLanguageCode,
		},
	)
	require.NoError(t, err)
	require.Empty(t, values.GetItems())

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: floatAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 7.091,
					},
				},
				{
					AttributeId: intAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 6,
					},
				},
				{
					AttributeId: stringAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:        pb.AttrAttributeType_STRING,
						Valid:       true,
						StringValue: "test",
					},
				},
				{
					AttributeId: boolAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_BOOLEAN,
						Valid:     true,
						BoolValue: true,
					},
				},
				{
					AttributeId: listAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{1},
					},
				},
				{
					AttributeId: treeAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{25},
					},
				},
				{
					AttributeId: treeMultipleAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{28, 29},
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	values, err = client.GetValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrValuesRequest{
			ItemId:   itemID,
			Language: schema.EnglishLanguageCode,
		},
	)
	require.NoError(t, err)
	requireValues(t, values)

	// check user values by item_id
	userValues, err := client.GetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrUserValuesRequest{
			ItemId:   itemID,
			Language: schema.EnglishLanguageCode,
			Fields: &pb.AttrUserValuesFields{
				ValueText: true,
			},
		},
	)
	require.NoError(t, err)
	requireUserValues(t, userValues)
}

func TestGetEmptyValues(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "TestGetEmptyValues",
	})

	values, err := client.GetValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrValuesRequest{
			ItemId:   itemID,
			Language: schema.EnglishLanguageCode,
		},
	)
	require.NoError(t, err)
	require.Empty(t, values.GetItems())

	t.Helper()

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: floatEmptyAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_FLOAT,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: intEmptyAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_INTEGER,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: stringEmptyAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_STRING,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: boolEmptyAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_BOOLEAN,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: listEmptyAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						IsEmpty:   true,
						ListValue: []int64{},
					},
				},
				{
					AttributeId: treeEmptyAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						IsEmpty:   true,
						ListValue: []int64{},
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	values, err = client.GetValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrValuesRequest{
			ItemId:   itemID,
			Language: schema.EnglishLanguageCode,
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, values.GetItems())

	var (
		floatEmptyFound  bool
		intEmptyFound    bool
		stringEmptyFound bool
		boolEmptyFound   bool
		listEmptyFound   bool
		treeEmptyFound   bool
	)

	for _, val := range values.GetItems() {
		switch val.GetAttributeId() {
		case floatEmptyAttributeID:
			floatEmptyFound = true

			require.True(t, val.GetValue().GetIsEmpty())
			require.True(t, val.GetValue().GetValid())
		case intEmptyAttributeID:
			intEmptyFound = true

			require.True(t, val.GetValue().GetIsEmpty())
			require.True(t, val.GetValue().GetValid())

		case stringEmptyAttributeID:
			stringEmptyFound = true

			require.True(t, val.GetValue().GetIsEmpty())
			require.True(t, val.GetValue().GetValid())
		case boolEmptyAttributeID:
			boolEmptyFound = true

			require.True(t, val.GetValue().GetIsEmpty())
			require.True(t, val.GetValue().GetValid())
		case listEmptyAttributeID:
			listEmptyFound = true

			require.True(t, val.GetValue().GetIsEmpty())
			require.True(t, val.GetValue().GetValid())
		case treeEmptyAttributeID:
			treeEmptyFound = true

			require.True(t, val.GetValue().GetIsEmpty())
			require.True(t, val.GetValue().GetValid())
		}
	}

	require.True(t, floatEmptyFound)
	require.True(t, intEmptyFound)
	require.True(t, stringEmptyFound)
	require.True(t, boolEmptyFound)
	require.True(t, listEmptyFound)
	require.True(t, treeEmptyFound)
}

func TestGetUserValuesRequiresItemID(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	client := pb.NewAttrsClient(conn)
	for _, id := range []int64{0, -1} {
		_, err := client.GetUserValues(
			metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
			&pb.AttrUserValuesRequest{ItemId: id},
		)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestConflictItemNames(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, err := cnt.AttrsRepository(ctx)
	require.NoError(t, err)
	first := createItem(t, &pb.Item{ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE, Name: "Conflict <A>"})
	second := createItem(t, &pb.Item{ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE, Name: "Conflict B"})
	client := pb.NewItemsClient(conn)
	names, err := repo.ConflictItemNames(
		ctx,
		[]schema.AttrsValueRow{{ItemID: first}, {ItemID: second}, {ItemID: first}},
		"ru",
	)
	require.NoError(t, err)
	require.Len(t, names, 2)

	for _, id := range []int64{first, second} {
		item, err := client.Item(ctx, &pb.ItemRequest{Id: id, Language: "ru", Fields: &pb.ItemFields{NameHtml: true}})
		require.NoError(t, err)
		require.NotEmpty(t, item.GetNameHtml())
		require.Equal(t, item.GetNameHtml(), names[id])
	}
}

func TestConflicts(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()

	kc := cnt.Keycloak()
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

	client := pb.NewAttrsClient(conn)

	_, err = client.GetConflicts(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken.AccessToken),
		&pb.AttrConflictsRequest{Filter: pb.AttrConflictsRequest_Filter(-1)},
	)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = client.GetConflicts(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.AttrConflictsRequest{
			Filter:   pb.AttrConflictsRequest_ALL,
			Page:     0,
			Language: schema.EnglishLanguageCode,
		},
	)
	require.NoError(t, err)

	_, err = client.GetConflicts(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.AttrConflictsRequest{
			Filter:   pb.AttrConflictsRequest_MINUS_WEIGHT,
			Page:     0,
			Language: schema.EnglishLanguageCode,
		},
	)
	require.NoError(t, err)

	_, err = client.GetConflicts(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.AttrConflictsRequest{
			Filter:   pb.AttrConflictsRequest_I_DISAGREE,
			Page:     0,
			Language: schema.EnglishLanguageCode,
		},
	)
	require.NoError(t, err)

	_, err = client.GetConflicts(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.AttrConflictsRequest{
			Filter:   pb.AttrConflictsRequest_DO_NOT_AGREE_WITH_ME,
			Page:     0,
			Language: "en",
		},
	)
	require.NoError(t, err)
}

func TestValuesInherits(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		Name:       "TestValuesInherits Parent",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		IsGroup:    true,
	})

	childItemID := createItem(t, &pb.Item{
		Name:       "TestValuesInherits Child",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	itemsClient := pb.NewItemsClient(conn)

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

	_, err = itemsClient.CreateItemParent(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParent{
			ItemId: childItemID, ParentId: itemID, Catname: "vehicle1",
		},
	)
	require.NoError(t, err)

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: intAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 77,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	for _, currentItemID := range []int64{itemID, childItemID} {
		values, err := client.GetValues(
			metadata.AppendToOutgoingContext(
				ctx,
				authn.AuthorizationHeader,
				bearerPrefix+token.AccessToken,
			),
			&pb.AttrValuesRequest{
				ItemId:   currentItemID,
				Language: "en",
			},
		)
		require.NoError(t, err)
		require.NotEmpty(t, values.GetItems())

		var intFound bool

		for _, val := range values.GetItems() {
			require.Equal(t, val.GetItemId(), currentItemID)

			if val.GetAttributeId() == intAttributeID {
				intFound = true

				require.True(t, val.GetValue().GetValid())
				require.False(t, val.GetValue().GetIsEmpty())
				require.Equal(t, int32(77), val.GetValue().GetIntValue())
			}
		}

		require.True(t, intFound)
	}
}

func TestEngineValuesApplied(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	engineItemID := createItem(t, &pb.Item{
		Name:       "TestEngineValuesApplied Engine",
		ItemTypeId: pb.ItemType_ITEM_TYPE_ENGINE,
	})

	itemID := createItem(t, &pb.Item{
		Name:         "TestEngineValuesApplied Engine",
		ItemTypeId:   pb.ItemType_ITEM_TYPE_VEHICLE,
		EngineItemId: engineItemID,
	})

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: schema.EngineTypeAttr,
					ItemId:      engineItemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_TREE,
						Valid:     true,
						ListValue: []int64{104, 105},
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// A later edit to the parent must not override the vehicle's own engine.
	parent := hierarchyGroup(t, "Different engine")
	authorized := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	_, err = pb.NewItemsClient(conn).CreateItemParent(authorized, &pb.ItemParent{
		ItemId: itemID, ParentId: parent, Catname: "with-engine", Type: pb.ItemParentType_ITEM_TYPE_DEFAULT,
	})
	require.NoError(t, err)
	_, err = client.SetUserValues(authorized, &pb.AttrSetUserValuesRequest{Items: []*pb.AttrUserValue{
		{
			ItemId:      parent,
			AttributeId: schema.EngineTypeAttr,
			Value:       &pb.AttrValueValue{Valid: true, ListValue: []int64{105}},
		},
	}})
	require.NoError(t, err)

	// check values
	for _, currentItemID := range []int64{itemID, engineItemID} {
		values, err := client.GetValues(
			metadata.AppendToOutgoingContext(
				ctx,
				authn.AuthorizationHeader,
				bearerPrefix+token.AccessToken,
			),
			&pb.AttrValuesRequest{
				ItemId:   currentItemID,
				Language: "en",
			},
		)
		require.NoError(t, err)
		require.NotEmpty(t, values.GetItems())

		var attributeFound bool

		for _, val := range values.GetItems() {
			require.Equal(t, val.GetItemId(), currentItemID)

			if val.GetAttributeId() == schema.EngineTypeAttr {
				attributeFound = true

				require.True(t, val.GetValue().GetValid())
				require.False(t, val.GetValue().GetIsEmpty())
				require.Equal(t, []int64{104}, val.GetValue().GetListValue())
			}
		}

		require.True(t, attributeFound)
	}
}

func TestSetUserValuesList(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		Name:       "TestSetUserValuesList",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	cases := []struct {
		Input   []int64
		IsEmpty bool
		Output  []int64
	}{
		{
			Input:   []int64{999},
			IsEmpty: false,
			Output:  []int64{},
		},
		{
			Input:   []int64{1, 104, 105},
			IsEmpty: false,
			Output:  []int64{104},
		},
		{
			Input:   []int64{105, 104},
			IsEmpty: false,
			Output:  []int64{104},
		},
		{
			Input:   []int64{},
			IsEmpty: false,
			Output:  []int64{},
		},
		{
			Input:   []int64{},
			IsEmpty: true,
			Output:  nil,
		},
	}

	for _, testCase := range cases {
		_, err = client.SetUserValues(
			metadata.AppendToOutgoingContext(
				t.Context(),
				authn.AuthorizationHeader,
				bearerPrefix+token.AccessToken,
			),
			&pb.AttrSetUserValuesRequest{
				Items: []*pb.AttrUserValue{
					{
						AttributeId: schema.EngineTypeAttr,
						ItemId:      itemID,
						Value: &pb.AttrValueValue{
							Type:      pb.AttrAttributeType_TREE,
							Valid:     true,
							IsEmpty:   testCase.IsEmpty,
							ListValue: testCase.Input,
						},
					},
				},
			},
		)
		require.NoError(t, err)

		// check values
		values, err := client.GetValues(
			metadata.AppendToOutgoingContext(
				ctx,
				authn.AuthorizationHeader,
				bearerPrefix+token.AccessToken,
			),
			&pb.AttrValuesRequest{
				ItemId:   itemID,
				Language: "en",
			},
		)
		require.NoError(t, err)

		if len(testCase.Output) == 0 && !testCase.IsEmpty {
			require.Empty(t, values.GetItems())
		} else {
			require.NotEmpty(t, values.GetItems())

			var attributeFound bool

			for _, val := range values.GetItems() {
				require.Equal(t, val.GetItemId(), itemID)

				if val.GetAttributeId() == schema.EngineTypeAttr {
					attributeFound = true

					require.True(t, val.GetValue().GetValid())
					require.Equal(t, testCase.IsEmpty, val.GetValue().GetIsEmpty())
					require.Equal(t, testCase.Output, val.GetValue().GetListValue())
				}
			}

			require.True(t, attributeFound)
		}
	}
}

func TestSetValuesRaceConditions(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		Name:       "TestSetValuesRaceConditions",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	cases := []struct {
		AttributeID int64
		Value       *pb.AttrValueValue
	}{
		{
			AttributeID: schema.EngineTypeAttr,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_TREE,
				Valid:     true,
				IsEmpty:   false,
				ListValue: []int64{999},
			},
		},
		{
			AttributeID: schema.EngineTypeAttr,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_TREE,
				Valid:     true,
				IsEmpty:   false,
				ListValue: []int64{1, 104, 105},
			},
		},
		{
			AttributeID: schema.EngineTypeAttr,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_TREE,
				Valid:     true,
				IsEmpty:   false,
				ListValue: []int64{105, 104},
			},
		},
		{
			AttributeID: schema.EngineTypeAttr,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_TREE,
				Valid:     true,
				IsEmpty:   false,
				ListValue: []int64{},
			},
		},
		{
			AttributeID: schema.EngineTypeAttr,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_TREE,
				Valid:     true,
				IsEmpty:   true,
				ListValue: []int64{},
			},
		},
		{
			AttributeID: floatEmptyAttributeID,
			Value: &pb.AttrValueValue{
				Type:    pb.AttrAttributeType_FLOAT,
				Valid:   true,
				IsEmpty: true,
			},
		},
		{
			AttributeID: intEmptyAttributeID,
			Value: &pb.AttrValueValue{
				Type:    pb.AttrAttributeType_INTEGER,
				Valid:   true,
				IsEmpty: true,
			},
		},
		{
			AttributeID: stringEmptyAttributeID,
			Value: &pb.AttrValueValue{
				Type:    pb.AttrAttributeType_STRING,
				Valid:   true,
				IsEmpty: true,
			},
		},
		{
			AttributeID: boolEmptyAttributeID,
			Value: &pb.AttrValueValue{
				Type:    pb.AttrAttributeType_BOOLEAN,
				Valid:   true,
				IsEmpty: true,
			},
		},
		{
			AttributeID: listEmptyAttributeID,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_LIST,
				Valid:     true,
				IsEmpty:   true,
				ListValue: []int64{},
			},
		},
		{
			AttributeID: treeEmptyAttributeID,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_LIST,
				Valid:     true,
				IsEmpty:   true,
				ListValue: []int64{},
			},
		},
		{
			AttributeID: floatAttributeID,
			Value: &pb.AttrValueValue{
				Type:       pb.AttrAttributeType_FLOAT,
				Valid:      true,
				FloatValue: 7.091,
			},
		},
		{
			AttributeID: intAttributeID,
			Value: &pb.AttrValueValue{
				Type:     pb.AttrAttributeType_INTEGER,
				Valid:    true,
				IntValue: 6,
			},
		},
		{
			AttributeID: stringAttributeID,
			Value: &pb.AttrValueValue{
				Type:        pb.AttrAttributeType_STRING,
				Valid:       true,
				StringValue: "test",
			},
		},
		{
			AttributeID: boolAttributeID,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_BOOLEAN,
				Valid:     true,
				BoolValue: true,
			},
		},
		{
			AttributeID: listAttributeID,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_LIST,
				Valid:     true,
				ListValue: []int64{1},
			},
		},
		{
			AttributeID: treeAttributeID,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_LIST,
				Valid:     true,
				ListValue: []int64{25},
			},
		},
		{
			AttributeID: treeMultipleAttributeID,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_LIST,
				Valid:     true,
				ListValue: []int64{28, 29},
			},
		},
	}

	wg := sync.WaitGroup{}

	for range 3 {
		for _, testCase := range cases {
			wg.Add(1)

			go func(ctx context.Context) {
				defer wg.Done()

				_, err := client.SetUserValues(
					metadata.AppendToOutgoingContext(
						ctx,
						authn.AuthorizationHeader,
						bearerPrefix+token.AccessToken,
					),
					&pb.AttrSetUserValuesRequest{
						Items: []*pb.AttrUserValue{
							{
								AttributeId: schema.EngineTypeAttr,
								ItemId:      itemID,
								Value:       testCase.Value,
							},
						},
					},
				)
				assert.NoError(t, err)

				// check values
				_, err = client.GetValues(
					metadata.AppendToOutgoingContext(
						ctx,
						authn.AuthorizationHeader,
						bearerPrefix+token.AccessToken,
					),
					&pb.AttrValuesRequest{
						ItemId:   itemID,
						Language: "en",
					},
				)
				assert.NoError(t, err)
			}(ctx)
		}
	}

	wg.Wait()
}

func TestValuesInheritsThroughItem(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	usersClient := pb.NewUsersClient(conn)
	me, err := usersClient.Me(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.MeRequest{},
	)
	require.NoError(t, err)
	require.NotNil(t, me)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		Name:       "TestValuesInheritsThroughItem item",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		IsGroup:    true,
	})

	childItemID := createItem(t, &pb.Item{
		Name:       "TestValuesInheritsThroughItem child",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		IsGroup:    true,
	})

	inheritorItemID := createItem(t, &pb.Item{
		Name:       "TestValuesInheritsThroughItem interior",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	itemsClient := pb.NewItemsClient(conn)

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

	_, err = itemsClient.CreateItemParent(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParent{
			ItemId: childItemID, ParentId: itemID, Catname: "vehicle1",
		},
	)
	require.NoError(t, err)

	_, err = itemsClient.CreateItemParent(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.ItemParent{
			ItemId: inheritorItemID, ParentId: childItemID, Catname: "vehicle1",
		},
	)
	require.NoError(t, err)

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: intAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 77,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	for _, currentItemID := range []int64{itemID, childItemID, inheritorItemID} {
		values, err := client.GetValues(
			metadata.AppendToOutgoingContext(
				ctx,
				authn.AuthorizationHeader,
				bearerPrefix+token.AccessToken,
			),
			&pb.AttrValuesRequest{
				ItemId:   currentItemID,
				Language: "en",
			},
		)
		require.NoError(t, err)
		require.NotEmpty(t, values.GetItems())

		var intFound bool

		for _, val := range values.GetItems() {
			require.Equal(t, val.GetItemId(), currentItemID)

			if val.GetAttributeId() == intAttributeID {
				intFound = true

				require.True(t, val.GetValue().GetValid())
				require.False(t, val.GetValue().GetIsEmpty())
				require.Equal(t, int32(77), val.GetValue().GetIntValue())
			}
		}

		require.True(t, intFound)
	}

	// delete user value
	_, err = client.DeleteUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.DeleteAttrUserValuesRequest{
			AttributeId: intAttributeID,
			ItemId:      itemID,
			UserId:      me.GetId(),
		},
	)
	require.NoError(t, err)

	// check values
	for _, currentItemID := range []int64{itemID, childItemID, inheritorItemID} {
		values, err := client.GetValues(
			metadata.AppendToOutgoingContext(
				ctx,
				authn.AuthorizationHeader,
				bearerPrefix+token.AccessToken,
			),
			&pb.AttrValuesRequest{
				ItemId:   currentItemID,
				Language: "en",
			},
		)
		require.NoError(t, err)
		require.Empty(t, values.GetItems())
	}
}

func TestInheritedValueOverridden(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		Name:       "TestInheritedValueOverridden",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		IsGroup:    true,
	})

	childItemID := createItem(t, &pb.Item{
		Name:       "TestInheritedValueOverridden child",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	itemsClient := pb.NewItemsClient(conn)

	_, err = itemsClient.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.ItemParent{
			ItemId: childItemID, ParentId: itemID, Catname: "vehicle1",
		},
	)
	require.NoError(t, err)

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: intAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 77,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: intAttributeID,
					ItemId:      childItemID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 219,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	values, err := client.GetValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrValuesRequest{
			ItemId:   itemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, values.GetItems())

	intFound := false

	for _, val := range values.GetItems() {
		require.Equal(t, val.GetItemId(), itemID)

		if val.GetAttributeId() == intAttributeID {
			intFound = true

			require.True(t, val.GetValue().GetValid())
			require.False(t, val.GetValue().GetIsEmpty())
			require.Equal(t, int32(77), val.GetValue().GetIntValue())
		}
	}

	require.True(t, intFound)

	// check values
	values, err = client.GetValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrValuesRequest{
			ItemId:   childItemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, values.GetItems())

	intFound = false

	for _, val := range values.GetItems() {
		require.Equal(t, val.GetItemId(), childItemID)

		if val.GetAttributeId() == intAttributeID {
			intFound = true

			require.True(t, val.GetValue().GetValid())
			require.False(t, val.GetValue().GetIsEmpty())
			require.Equal(t, int32(219), val.GetValue().GetIntValue())
		}
	}

	require.True(t, intFound)
}

func TestMoveValues(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	srcItemID := createItem(t, &pb.Item{
		Name:       "TestMoveValues",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	destItemID := createItem(t, &pb.Item{
		Name:       "TestMoveValues dest",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: intAttributeID,
					ItemId:      srcItemID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 77,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	_, err = client.MoveUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.MoveAttrUserValuesRequest{
			SrcItemId:  srcItemID,
			DestItemId: destItemID,
		},
	)
	require.NoError(t, err)

	// check values
	values, err := client.GetValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrValuesRequest{
			ItemId:   destItemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, values.GetItems())

	intFound := false

	for _, val := range values.GetItems() {
		require.Equal(t, val.GetItemId(), destItemID)

		if val.GetAttributeId() == intAttributeID {
			intFound = true

			require.True(t, val.GetValue().GetValid())
			require.False(t, val.GetValue().GetIsEmpty())
			require.Equal(t, int32(77), val.GetValue().GetIntValue())
		}
	}

	require.True(t, intFound)

	// check values
	values, err = client.GetValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrValuesRequest{
			ItemId:   srcItemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.Empty(t, values.GetItems())
}

func TestValueDateMustChangesWhenValueChanged(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		Name:       "TestValueDateMustChangesWhenValueChanged",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	// set initial value
	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: intAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 77,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	values, err := client.GetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrUserValuesRequest{
			ItemId:   itemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, values.GetItems())
	require.Len(t, values.GetItems(), 1)
	value := values.GetItems()[0]

	require.Equal(t, itemID, value.GetItemId())
	require.Equal(t, intAttributeID, value.GetAttributeId())
	require.True(t, value.GetValue().GetValid())
	require.False(t, value.GetValue().GetIsEmpty())
	require.Equal(t, int32(77), value.GetValue().GetIntValue())

	// set secondary value
	time.Sleep(time.Second)

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: intAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 78,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	values, err = client.GetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrUserValuesRequest{
			ItemId:   itemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, values.GetItems())
	require.Len(t, values.GetItems(), 1)
	secondaryValue := values.GetItems()[0]

	require.Equal(t, itemID, secondaryValue.GetItemId())
	require.Equal(t, intAttributeID, secondaryValue.GetAttributeId())
	require.True(t, secondaryValue.GetValue().GetValid())
	require.False(t, secondaryValue.GetValue().GetIsEmpty())
	require.Equal(t, int32(78), secondaryValue.GetValue().GetIntValue())

	require.NotEqual(t, value.GetUpdateTime().AsTime(), secondaryValue.GetUpdateTime().AsTime())

	// set secondary value again
	time.Sleep(time.Second)

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: intAttributeID,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 78,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	values, err = client.GetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrUserValuesRequest{
			ItemId:   itemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, values.GetItems())
	require.Len(t, values.GetItems(), 1)
	thirdValue := values.GetItems()[0]

	require.Equal(t, itemID, thirdValue.GetItemId())
	require.Equal(t, intAttributeID, thirdValue.GetAttributeId())
	require.True(t, thirdValue.GetValue().GetValid())
	require.False(t, thirdValue.GetValue().GetIsEmpty())
	require.Equal(t, int32(78), thirdValue.GetValue().GetIntValue())

	require.Equal(t, secondaryValue.GetUpdateTime().AsTime(), thirdValue.GetUpdateTime().AsTime())
}

func TestNonMultipleValuesFiltered(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		Name:       "TestNonMultipleValuesFiltered",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	// set value
	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: 20,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{1, 2},
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	values, err := client.GetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrUserValuesRequest{
			ItemId:   itemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, values.GetItems())
	require.Len(t, values.GetItems(), 1)
	value := values.GetItems()[0]

	require.Equal(t, itemID, value.GetItemId())
	require.Equal(t, int64(20), value.GetAttributeId())
	require.True(t, value.GetValue().GetValid())
	require.False(t, value.GetValue().GetIsEmpty())
	require.Len(t, value.GetValue().GetListValue(), 1)
}

func TestEmptyListValueConsiderAsNonValid(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		Name:       "TestEmptyListValueConsiderAsNonValid",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	// set value
	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: 20,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{},
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	userValues, err := client.GetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrUserValuesRequest{
			ItemId:   itemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.Empty(t, userValues.GetItems())
}

func TestEmptyStringValueConsiderAsNonValid(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		Name:       "TestEmptyStringValueConsiderAsNonValid",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	// set value
	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: 8,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:        pb.AttrAttributeType_STRING,
						Valid:       true,
						StringValue: "",
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	userValues, err := client.GetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrUserValuesRequest{
			ItemId:   itemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.Empty(t, userValues.GetItems())
}

func TestSpecifications(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)
	itemsClient := pb.NewItemsClient(conn)

	itemID := createItem(t, &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "Test",
		Body:       "E31",
	})

	random := newFixtureRand()
	randomInt := random.Int()

	engineName := fmt.Sprintf("Peugeot-%d-Engine", randomInt)
	engineID := createItem(t, &pb.Item{
		Name:       engineName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_ENGINE,
	})

	_, err = itemsClient.UpdateItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.UpdateItemRequest{
			Item: &pb.Item{
				Id:            itemID,
				EngineItemId:  engineID,
				EngineInherit: false,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id", "engine_inherit"}},
		},
	)
	require.NoError(t, err)

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: schema.EngineTypeAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_TREE,
						Valid:     true,
						IsEmpty:   false,
						ListValue: []int64{105},
					},
				},
				{
					AttributeId: schema.EngineCylinderDiameter,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_FLOAT,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: schema.WidthAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_INTEGER,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: schema.RearSuspensionType,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_STRING,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: schema.ABSAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_BOOLEAN,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: schema.EnginePlacementOrientationAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						IsEmpty:   true,
						ListValue: []int64{},
					},
				},
				{
					AttributeId: schema.DriveUnitAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						IsEmpty:   true,
						ListValue: []int64{},
					},
				},
				{
					AttributeId: schema.TurningDiameterAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 7.091,
					},
				},
				{
					AttributeId: schema.LengthAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 6,
					},
				},
				{
					AttributeId: schema.FrontSuspensionTypeAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:        pb.AttrAttributeType_STRING,
						Valid:       true,
						StringValue: "suspension test",
					},
				},
				{
					AttributeId: schema.SpeedLimiterAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_BOOLEAN,
						Valid:     true,
						BoolValue: true,
					},
				},
				{
					AttributeId: schema.EnginePlacementPlacementAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{1},
					},
				},
				{
					AttributeId: schema.FuelSupplySystemAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{25},
					},
				},
				{
					AttributeId: schema.FuelTypeAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{28, 29},
					},
				},
				{
					AttributeId: schema.EngineConfigurationCylindersCountAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Valid:    true,
						IntValue: 6,
					},
				},
				{
					AttributeId: schema.EngineConfigurationCylindersLayoutAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Valid:     true,
						ListValue: []int64{8},
					},
				},
				{
					AttributeId: schema.EngineConfigurationValvesCountAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Valid:    true,
						IntValue: 4,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	res, err := client.GetSpecifications(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.GetSpecificationsRequest{
			ItemId:   itemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.Contains(t, res.GetHtml(), "Piston")
	require.NotContains(t, res.GetHtml(), "cylinder diameter")
	require.Contains(t, res.GetHtml(), "diameter")
	require.Contains(t, res.GetHtml(), `7.1 <span class="unit" title="meter">m</span>`)
	require.Contains(t, res.GetHtml(), "geometry")
	require.Contains(t, res.GetHtml(), "dimensions")
	require.Contains(t, res.GetHtml(), "length")
	require.Contains(t, res.GetHtml(), `6 <span class="unit" title="millimeter">mm</span>`)
	require.Contains(t, res.GetHtml(), "suspension and steering")
	require.Contains(t, res.GetHtml(), "front suspension type (deprecated)")
	require.Contains(t, res.GetHtml(), "suspension test")
	require.Contains(t, res.GetHtml(), "dynamic properties")
	require.Contains(t, res.GetHtml(), "speed limiter")
	require.Contains(t, res.GetHtml(), "yes")
	require.Contains(t, res.GetHtml(), "location")
	require.Contains(t, res.GetHtml(), "at front")
	require.Contains(t, res.GetHtml(), "supply system")
	require.Contains(t, res.GetHtml(), "2 carburetors")
	require.Contains(t, res.GetHtml(), "fuel")
	require.Contains(t, res.GetHtml(), "petrol")
	require.Contains(t, res.GetHtml(), "hydrogen")
	require.Contains(t, res.GetHtml(), "V6/4")
	require.Contains(t, res.GetHtml(), engineName)
}

func TestSpecificationLanguage(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	ctx = metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	id := createItem(t, &pb.Item{ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE, Name: "Specification car"})
	client := pb.NewAttrsClient(conn)

	names := map[string]string{"en": "Specification car", "ru": "Тестовый автомобиль"}
	for lang, name := range names {
		_, err := pb.NewItemsClient(conn).UpdateItemLanguage(ctx, &pb.ItemLanguage{
			ItemId: id, Language: lang, Name: name,
		})
		require.NoError(t, err)
	}

	for lang, name := range names {
		response, err := client.GetSpecifications(ctx, &pb.GetSpecificationsRequest{ItemId: id, Language: lang})
		require.NoError(t, err)
		require.Contains(t, response.GetHtml(), name)
	}

	parentID := createItem(t, &pb.Item{ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE, Name: "Parent", IsGroup: true})
	itemsClient := pb.NewItemsClient(conn)
	_, err = itemsClient.CreateItemParent(ctx, &pb.ItemParent{ItemId: id, ParentId: parentID})
	require.NoError(t, err)

	parentNames := map[string]string{"en": "Model variant", "ru": "Вариант модели"}
	for lang, name := range parentNames {
		_, err := itemsClient.SetItemParentLanguage(ctx, &pb.ItemParentLanguage{
			ItemId: id, ParentId: parentID, Language: lang, Name: name,
		})
		require.NoError(t, err)
	}

	for lang, name := range parentNames {
		response, err := client.GetChildSpecifications(
			ctx,
			&pb.GetSpecificationsRequest{ItemId: parentID, Language: lang},
		)
		require.NoError(t, err)
		require.Contains(t, response.GetHtml(), name)
	}
}

func TestChildSpecificationsWithoutChildren(t *testing.T) {
	t.Parallel()

	client := pb.NewAttrsClient(conn)
	for _, id := range []int64{0, -1} {
		_, err := client.GetSpecifications(t.Context(), &pb.GetSpecificationsRequest{ItemId: id})
		require.Equal(t, codes.InvalidArgument, status.Code(err))

		_, err = client.GetChildSpecifications(t.Context(), &pb.GetSpecificationsRequest{ItemId: id})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	id := createItem(t, &pb.Item{ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE, Name: "Leaf"})
	response, err := client.GetChildSpecifications(
		t.Context(),
		&pb.GetSpecificationsRequest{ItemId: id, Language: "en"},
	)
	require.NoError(t, err)
	require.NotContains(t, response.GetHtml(), `<th class="text-center">`)
}

func TestChildSpecifications(t *testing.T) { //nolint:maintidx // Keep the full inheritance scenario together.
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)
	itemsClient := pb.NewItemsClient(conn)

	itemID := createItem(t, &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "Test",
		Body:       "E31",
		IsGroup:    true,
	})

	child1ID := createItem(t, &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "Test Child 1",
		Body:       "E31",
	})

	_, err = itemsClient.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.ItemParent{
			ItemId:   child1ID,
			ParentId: itemID,
		},
	)
	require.NoError(t, err)

	child2ID := createItem(t, &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "Test Child 1",
		Body:       "E31",
	})

	random := newFixtureRand()
	randomInt := random.Int()

	_, err = itemsClient.CreateItemParent(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.ItemParent{
			ItemId:   child2ID,
			ParentId: itemID,
		},
	)
	require.NoError(t, err)

	engineName := fmt.Sprintf("Peugeot-%d-Engine", randomInt)
	engineID := createItem(t, &pb.Item{
		Name:       engineName,
		IsGroup:    true,
		ItemTypeId: pb.ItemType_ITEM_TYPE_ENGINE,
	})

	_, err = itemsClient.UpdateItem(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.UpdateItemRequest{
			Item: &pb.Item{
				Id:            child1ID,
				EngineItemId:  engineID,
				EngineInherit: false,
			},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"engine_item_id", "engine_inherit"}},
		},
	)
	require.NoError(t, err)

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: schema.FuelSupplySystemAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{25},
					},
				},
				{
					AttributeId: schema.EngineCylinderDiameter,
					ItemId:      child1ID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_FLOAT,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: schema.WidthAttr,
					ItemId:      child2ID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_INTEGER,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: schema.ABSAttr,
					ItemId:      child1ID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_BOOLEAN,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: schema.EngineTypeAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_TREE,
						Valid:     true,
						IsEmpty:   false,
						ListValue: []int64{105},
					},
				},
				{
					AttributeId: schema.EnginePlacementOrientationAttr,
					ItemId:      child2ID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						IsEmpty:   true,
						ListValue: []int64{},
					},
				},
				{
					AttributeId: schema.DriveUnitAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						IsEmpty:   true,
						ListValue: []int64{},
					},
				},
				{
					AttributeId: schema.TurningDiameterAttr,
					ItemId:      child1ID,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 7.091,
					},
				},
				{
					AttributeId: schema.LengthAttr,
					ItemId:      child2ID,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_INTEGER,
						Valid:    true,
						IntValue: 6,
					},
				},
				{
					AttributeId: schema.FrontSuspensionTypeAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:        pb.AttrAttributeType_STRING,
						Valid:       true,
						StringValue: "suspension test",
					},
				},
				{
					AttributeId: schema.RearSuspensionType,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:    pb.AttrAttributeType_STRING,
						Valid:   true,
						IsEmpty: true,
					},
				},
				{
					AttributeId: schema.SpeedLimiterAttr,
					ItemId:      child1ID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_BOOLEAN,
						Valid:     true,
						BoolValue: true,
					},
				},
				{
					AttributeId: schema.EnginePlacementPlacementAttr,
					ItemId:      child2ID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{1},
					},
				},

				{
					AttributeId: schema.FuelTypeAttr,
					ItemId:      child1ID,
					Value: &pb.AttrValueValue{
						Type:      pb.AttrAttributeType_LIST,
						Valid:     true,
						ListValue: []int64{28, 29},
					},
				},
				{
					AttributeId: schema.EngineConfigurationCylindersCountAttr,
					ItemId:      child2ID,
					Value: &pb.AttrValueValue{
						Valid:    true,
						IntValue: 6,
					},
				},
				{
					AttributeId: schema.EngineConfigurationCylindersLayoutAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Valid:     true,
						ListValue: []int64{8},
					},
				},
				{
					AttributeId: schema.EngineConfigurationValvesCountAttr,
					ItemId:      child1ID,
					Value: &pb.AttrValueValue{
						Valid:    true,
						IntValue: 4,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	res, err := client.GetChildSpecifications(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.GetSpecificationsRequest{
			ItemId:   itemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.Contains(t, res.GetHtml(), "Piston")
	require.NotContains(t, res.GetHtml(), "cylinder diameter")
	require.Contains(t, res.GetHtml(), "diameter")
	require.Contains(t, res.GetHtml(), `7.1 <span class="unit" title="meter">m</span>`)
	require.Contains(t, res.GetHtml(), "geometry")
	require.Contains(t, res.GetHtml(), "dimensions")
	require.Contains(t, res.GetHtml(), "length")
	require.Contains(t, res.GetHtml(), `6 <span class="unit" title="millimeter">mm</span>`)
	require.Contains(t, res.GetHtml(), "suspension and steering")
	require.Contains(t, res.GetHtml(), "front suspension type (deprecated)")
	require.Contains(t, res.GetHtml(), "suspension test")
	require.Contains(t, res.GetHtml(), "dynamic properties")
	require.Contains(t, res.GetHtml(), "speed limiter")
	require.Contains(t, res.GetHtml(), "yes")
	require.Contains(t, res.GetHtml(), "location")
	require.Contains(t, res.GetHtml(), "at front")
	require.Contains(t, res.GetHtml(), "supply system")
	require.Contains(t, res.GetHtml(), "2 carburetors")
	require.Contains(t, res.GetHtml(), "fuel")
	require.Contains(t, res.GetHtml(), "petrol")
	require.Contains(t, res.GetHtml(), "hydrogen")
	require.Contains(t, res.GetHtml(), "V?/4")
	require.Contains(t, res.GetHtml(), "V6")
	require.Contains(t, res.GetHtml(), engineName)
}

func TestLocalizedFormat(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "Test",
		Body:       "E31",
		IsGroup:    true,
	})

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: schema.MaxSpeedAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 250,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	res, err := client.GetSpecifications(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.GetSpecificationsRequest{
			ItemId:   itemID,
			Language: "en",
		},
	)
	require.NoError(t, err)
	require.Contains(t, res.GetHtml(), "250.0")

	res, err = client.GetSpecifications(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.GetSpecificationsRequest{
			ItemId:   itemID,
			Language: schema.RussianLanguageCode,
		},
	)
	require.NoError(t, err)
	require.Contains(t, res.GetHtml(), "250,0")
}

func TestSetUserValuesIsEmpty(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cfg := cnt.Config()
	kc := cnt.Keycloak()
	token, err := kc.Login(ctx, keycloakClientID, "", cfg.Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	require.NotNil(t, token)

	client := pb.NewAttrsClient(conn)

	itemID := createItem(t, &pb.Item{
		Name:       "TestSetUserValuesIsEmpty",
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
	})

	_, err = client.SetUserValues(
		metadata.AppendToOutgoingContext(
			t.Context(),
			authn.AuthorizationHeader,
			bearerPrefix+token.AccessToken,
		),
		&pb.AttrSetUserValuesRequest{
			Items: []*pb.AttrUserValue{
				{
					AttributeId: schema.EngineTypeAttr,
					ItemId:      itemID,
					Value: &pb.AttrValueValue{
						Valid:   true,
						IsEmpty: true,
					},
				},
			},
		},
	)
	require.NoError(t, err)

	// check values
	values, err := client.GetUserValues(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken),
		&pb.AttrUserValuesRequest{
			ItemId:   itemID,
			Language: "en",
		},
	)
	require.NoError(t, err)

	index := slices.IndexFunc(values.GetItems(), func(value *pb.AttrUserValue) bool {
		return value.GetAttributeId() == schema.EngineTypeAttr
	})
	require.NotEqual(t, -1, index)
	require.True(t, values.GetItems()[index].GetValue().GetIsEmpty())
}

func TestChart(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := pb.NewAttrsClient(conn)

	_, err := client.GetChartParameters(
		ctx,
		&emptypb.Empty{},
	)
	require.NoError(t, err)

	_, err = client.GetChartData(
		ctx,
		&pb.ChartDataRequest{Id: schema.LengthAttr},
	)
	require.NoError(t, err)

	for _, id := range []int64{0, schema.BootVolumeAttr} {
		_, err = client.GetChartData(ctx, &pb.ChartDataRequest{Id: id})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestSpecificationChartsJSON(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	const collection = "/api/v3/specification-charts"

	get := func(path string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))

		return res
	}

	res := get(collection)
	require.Equal(t, http.StatusOK, res.Code)

	var charts pb.ChartParameters
	require.NoError(t, protojson.Unmarshal(res.Body.Bytes(), &charts))
	require.True(t, slices.ContainsFunc(charts.GetParameters(), func(p *pb.ChartParameter) bool {
		return p.GetId() == schema.LengthAttr
	}))

	res = get(collection + "/" + strconv.FormatInt(schema.LengthAttr, 10))
	require.Equal(t, http.StatusOK, res.Code)

	var chart pb.ChartData
	require.NoError(t, protojson.Unmarshal(res.Body.Bytes(), &chart))
	require.Equal(t, http.StatusBadRequest, get(collection+"/invalid").Code)
	require.Equal(t, http.StatusBadRequest, get(collection+"/0").Code)
}

func TestMoveValuesInvalidIDs(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	ctx = metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	client := pb.NewAttrsClient(conn)

	for _, invalidID := range []int64{0, -1} {
		for _, req := range []*pb.MoveAttrUserValuesRequest{
			{SrcItemId: invalidID, DestItemId: 1},
			{SrcItemId: 1, DestItemId: invalidID},
		} {
			_, err := client.MoveUserValues(ctx, req)
			require.Equal(t, codes.InvalidArgument, status.Code(err))
		}
	}

	existingID := createItem(t, &pb.Item{Name: "Move values validation", ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
	for _, req := range []*pb.MoveAttrUserValuesRequest{
		{SrcItemId: existingID, DestItemId: math.MaxInt64},
		{SrcItemId: math.MaxInt64, DestItemId: existingID},
		{SrcItemId: math.MaxInt64, DestItemId: math.MaxInt64},
	} {
		_, err := client.MoveUserValues(ctx, req)
		require.Equal(t, codes.NotFound, status.Code(err))
		require.ErrorContains(t, err, strconv.FormatInt(math.MaxInt64, 10))
	}

	_, err = client.MoveUserValues(ctx, &pb.MoveAttrUserValuesRequest{SrcItemId: existingID, DestItemId: existingID})
	require.NoError(t, err)
}

func TestMoveValuesConflict(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	ctx = metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	client := pb.NewAttrsClient(conn)
	src := createItem(t, &pb.Item{Name: "Move conflict source", ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
	dst := createItem(t, &pb.Item{Name: "Move conflict target", ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE})
	_, err = client.SetUserValues(ctx, &pb.AttrSetUserValuesRequest{Items: []*pb.AttrUserValue{
		{ItemId: src, AttributeId: intAttributeID, Value: &pb.AttrValueValue{Valid: true, IntValue: 88}},
		{ItemId: src, AttributeId: stringAttributeID, Value: &pb.AttrValueValue{Valid: true, StringValue: "original"}},
		{ItemId: dst, AttributeId: stringAttributeID, Value: &pb.AttrValueValue{Valid: true, StringValue: "conflict"}},
	}})
	require.NoError(t, err)
	_, err = client.MoveUserValues(ctx, &pb.MoveAttrUserValuesRequest{SrcItemId: src, DestItemId: dst})
	require.Error(t, err)

	for id, want := range map[int64]int{src: 2, dst: 1} {
		values, err := client.GetValues(ctx, &pb.AttrValuesRequest{ItemId: id, Language: "en"})
		require.NoError(t, err)
		require.Len(t, values.GetItems(), want)
	}
}
