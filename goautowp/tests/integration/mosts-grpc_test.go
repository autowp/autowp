package integration

import (
	"fmt"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestMostsMenu(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := pb.NewMostsClient(conn)

	res, err := client.GetMenu(ctx, &pb.MostsMenuRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, res.GetYears())
	require.NotEmpty(t, res.GetVehicleTypes())
	require.NotEmpty(t, res.GetRatings())
}

func TestMostsInvalidFilters(t *testing.T) {
	t.Parallel()

	client := pb.NewMostsClient(conn)
	ctx := t.Context()

	_, err := client.GetMenu(ctx, &pb.MostsMenuRequest{BrandId: -1})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = client.GetItems(ctx, &pb.MostsItemsRequest{RatingCatname: "mighty"})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = client.GetItems(ctx, &pb.MostsItemsRequest{Language: "en", RatingCatname: "mighty", BrandId: -1})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = client.GetItems(ctx, &pb.MostsItemsRequest{
		Language: "en", RatingCatname: "mighty", TypeCatname: "missing-type",
	})
	require.Equal(t, codes.NotFound, status.Code(err))
}

func TestMostsRatings(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cfg := cnt.Config()
	client := pb.NewMostsClient(conn)
	itemsClient := pb.NewItemsClient(conn)
	attrsClient := pb.NewAttrsClient(conn)

	// admin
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

	random := newFixtureRand()

	for _, tt := range mostsRatingCases() {
		// random is a shared *rand.Rand (not safe for concurrent use); draw the value on the
		// parent goroutine before the parallel subtest starts.
		randomInt := random.Int()

		t.Run(tt.ratingCatname, func(t *testing.T) {
			t.Parallel()

			brandID := createItem(t, &pb.Item{ //nolint:contextcheck // createItem uses the subtest context.
				Name:       fmt.Sprintf("brand-%d", randomInt),
				IsGroup:    true,
				ItemTypeId: pb.ItemType_ITEM_TYPE_BRAND,
				Catname:    fmt.Sprintf("brand-%d", randomInt),
			})

			vehicle1ID := createItem(t, &pb.Item{ //nolint:contextcheck // createItem uses the subtest context.
				Name:       fmt.Sprintf("vehicle1-%d", randomInt),
				IsGroup:    true,
				ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
				BeginYear:  1930,
				EndYear:    1944,
			})

			// second vehicle
			vehicle2ID := createItem(t, &pb.Item{ //nolint:contextcheck // createItem uses the subtest context.
				Name:       fmt.Sprintf("vehicle2-%d", randomInt),
				IsGroup:    true,
				ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
				BeginYear:  1920,
				EndYear:    1950,
			})

			_, err := itemsClient.CreateItemParent(
				metadata.AppendToOutgoingContext(
					ctx,
					authn.AuthorizationHeader,
					bearerPrefix+adminToken.AccessToken,
				),
				&pb.ItemParent{
					ItemId: vehicle1ID, ParentId: brandID, Catname: fmt.Sprintf("vehicle1-%d", randomInt),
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
					ItemId: vehicle2ID, ParentId: brandID, Catname: fmt.Sprintf("vehicle2-%d", randomInt),
				},
			)
			require.NoError(t, err)

			for id := range tt.values1 {
				tt.values1[id].ItemId = vehicle1ID
			}

			_, err = attrsClient.SetUserValues(
				metadata.AppendToOutgoingContext(
					ctx,
					authn.AuthorizationHeader,
					bearerPrefix+adminToken.AccessToken,
				),
				&pb.AttrSetUserValuesRequest{Items: tt.values1},
			)
			require.NoError(t, err)

			for id := range tt.values2 {
				tt.values2[id].ItemId = vehicle2ID
			}

			_, err = attrsClient.SetUserValues(
				metadata.AppendToOutgoingContext(
					ctx,
					authn.AuthorizationHeader,
					bearerPrefix+adminToken.AccessToken,
				),
				&pb.AttrSetUserValuesRequest{Items: tt.values2},
			)
			require.NoError(t, err)

			// rating
			res, err := client.GetItems(ctx, &pb.MostsItemsRequest{
				Language:      schema.EnglishLanguageCode,
				YearsCatname:  "1930-39",
				RatingCatname: tt.ratingCatname,
				BrandId:       brandID,
			})
			require.NoError(t, err)
			require.NotEmpty(t, res.GetItems(), "item %d not found with years filter", vehicle1ID)
			require.Len(t, res.GetItems(), 2)
			require.Equal(t, vehicle1ID, res.GetItems()[0].GetItem().GetId())
			require.Equal(t, vehicle2ID, res.GetItems()[1].GetItem().GetId())
			require.Equal(t, tt.value1, res.GetItems()[0].GetValueHtml())
			require.Equal(t, tt.value2, res.GetItems()[1].GetValueHtml())
		})
	}
}

type ratingCase struct {
	ratingCatname string
	values1       []*pb.AttrUserValue
	values2       []*pb.AttrUserValue
	value1        string
	value2        string
}

func mostsRatingCases() []ratingCase {
	return []ratingCase{
		{
			ratingCatname: "dynamic",
			values1: []*pb.AttrUserValue{
				{
					AttributeId: schema.AccelerationTo100KmhAttr,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 1,
					},
				},
				{AttributeId: schema.AccelerationTo60MphAttr, Value: &pb.AttrValueValue{
					Type: pb.AttrAttributeType_FLOAT, Valid: true, FloatValue: 2,
				}},
			},
			values2: []*pb.AttrUserValue{
				{
					AttributeId: schema.AccelerationTo60MphAttr,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 10,
					},
				},
			},
			value1: `1.0 <span class="unit">` + "s to\u00a0100\u00a0km/h" + `</span>` +
				`<br />2.0 <span class="unit">` + "s to\u00a060\u00a0mph" + `</span>`,
			value2: `10.0 <span class="unit">` + "s to\u00a060\u00a0mph" + `</span>`,
		},
		{
			ratingCatname: "static",
			values1: []*pb.AttrUserValue{
				{
					AttributeId: schema.AccelerationTo100KmhAttr,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 10,
					},
				},
			},
			values2: []*pb.AttrUserValue{
				{
					AttributeId: schema.AccelerationTo60MphAttr,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 1,
					},
				},
			},
			value1: `10.0 <span class="unit">` + "s to\u00a0100\u00a0km/h" + `</span>`,
			value2: `1.0 <span class="unit">` + "s to\u00a060\u00a0mph" + `</span>`,
		},
		{
			ratingCatname: "fastest",
			values1: []*pb.AttrUserValue{
				{
					AttributeId: schema.MaxSpeedAttr,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 300,
					},
				},
			},
			values2: []*pb.AttrUserValue{
				{
					AttributeId: schema.MaxSpeedAttr,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 150,
					},
				},
			},
			value1: `300.0`,
			value2: `150.0`,
		},
		{
			ratingCatname: "slowest",
			values1: []*pb.AttrUserValue{
				{
					AttributeId: schema.MaxSpeedAttr,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 150,
					},
				},
			},
			values2: []*pb.AttrUserValue{
				{
					AttributeId: schema.MaxSpeedAttr,
					Value: &pb.AttrValueValue{
						Type:       pb.AttrAttributeType_FLOAT,
						Valid:      true,
						FloatValue: 300,
					},
				},
			},
			value1: `150.0`,
			value2: `300.0`,
		},
		{
			ratingCatname: "big-engine",
			values1: []*pb.AttrUserValue{
				{
					AttributeId: schema.EngineVolumeAttr,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_FLOAT,
						Valid:    true,
						IntValue: 6000,
					},
				},
			},
			values2: []*pb.AttrUserValue{
				{
					AttributeId: schema.EngineVolumeAttr,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_FLOAT,
						Valid:    true,
						IntValue: 1500,
					},
				},
			},
			value1: `6,000`,
			value2: `1,500`,
		},
		{
			ratingCatname: "small-engine",
			values1: []*pb.AttrUserValue{
				{
					AttributeId: schema.EngineVolumeAttr,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_FLOAT,
						Valid:    true,
						IntValue: 1500,
					},
				},
			},
			values2: []*pb.AttrUserValue{
				{
					AttributeId: schema.EngineVolumeAttr,
					Value: &pb.AttrValueValue{
						Type:     pb.AttrAttributeType_FLOAT,
						Valid:    true,
						IntValue: 6000,
					},
				},
			},
			value1: `1,500`,
			value2: `6,000`,
		},
		{
			ratingCatname: "bigbrakes",
			values1:       brakeValues(135),
			values2:       brakeValues(100),
			value1:        `135 × 30 <span class="unit">mm</span>`,
			value2:        `100 × 30 <span class="unit">mm</span>`,
		},
		{
			ratingCatname: "smallbrakes",
			values1:       brakeValues(100),
			values2:       brakeValues(135),
			value1:        `100 × 30 <span class="unit">mm</span>`,
			value2:        `135 × 30 <span class="unit">mm</span>`,
		},
		{
			ratingCatname: "mighty",
			values1:       engineValues(200),
			values2:       engineValues(100),
			value1: `200 <span class="unit">hp</span><p class="note">O6/4, ` +
				`6.0 <span class="unit">l</span>, turbo ×2</p>`,
			value2: `100 <span class="unit">hp</span><p class="note">O6/4, ` +
				`6.0 <span class="unit">l</span>, turbo ×2</p>`,
		},
		{
			ratingCatname: "weak",
			values1:       engineValues(100),
			values2:       engineValues(200),
			value1: `100 <span class="unit">hp</span><p class="note">O6/4, ` +
				`6.0 <span class="unit">l</span>, turbo ×2</p>`,
			value2: `200 <span class="unit">hp</span><p class="note">O6/4, ` +
				`6.0 <span class="unit">l</span>, turbo ×2</p>`,
		},
		{
			ratingCatname: "bigwheel",
			values1:       wheelValues(225),
			values2:       wheelValues(175),
			value1:        `175/75 R15.5<br />225/75 R15.5`,
			value2:        `175/75 R15.5`,
		},
		{
			ratingCatname: "smallwheel",
			values1:       wheelValues(175),
			values2:       wheelValues(225),
			value1:        `175/75 R15.5`,
			value2:        `175/75 R15.5<br />225/75 R15.5`,
		},
	}
}

func brakeValues(diameter float64) []*pb.AttrUserValue {
	return []*pb.AttrUserValue{
		{
			AttributeId: schema.RearBrakesDiameterAttr,
			Value: &pb.AttrValueValue{
				Type:       pb.AttrAttributeType_FLOAT,
				Valid:      true,
				FloatValue: diameter,
			},
		},
		{
			AttributeId: schema.RearBrakesThicknessAttr,
			Value: &pb.AttrValueValue{
				Type:       pb.AttrAttributeType_FLOAT,
				Valid:      true,
				FloatValue: 30,
			},
		},
		{
			AttributeId: schema.FrontBrakesDiameterAttr,
			Value: &pb.AttrValueValue{
				Type:       pb.AttrAttributeType_FLOAT,
				Valid:      true,
				FloatValue: diameter,
			},
		},
		{
			AttributeId: schema.FrontBrakesThicknessAttr,
			Value: &pb.AttrValueValue{
				Type:       pb.AttrAttributeType_FLOAT,
				Valid:      true,
				FloatValue: 30,
			},
		},
	}
}

func engineValues(power int32) []*pb.AttrUserValue {
	return []*pb.AttrUserValue{
		{
			AttributeId: schema.EnginePowerAttr,
			Value: &pb.AttrValueValue{
				Type:     pb.AttrAttributeType_INTEGER,
				Valid:    true,
				IntValue: power,
			},
		},
		{
			AttributeId: schema.EngineConfigurationCylindersLayoutAttr,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_LIST,
				Valid:     true,
				ListValue: []int64{10},
			},
		},
		{
			AttributeId: schema.EngineConfigurationCylindersCountAttr,
			Value: &pb.AttrValueValue{
				Type:     pb.AttrAttributeType_INTEGER,
				Valid:    true,
				IntValue: 6,
			},
		},
		{
			AttributeId: schema.EngineConfigurationValvesCountAttr,
			Value: &pb.AttrValueValue{
				Type:     pb.AttrAttributeType_INTEGER,
				Valid:    true,
				IntValue: 4,
			},
		},
		{
			AttributeId: schema.EngineTurboAttr,
			Value: &pb.AttrValueValue{
				Type:      pb.AttrAttributeType_LIST,
				Valid:     true,
				ListValue: []int64{48},
			},
		},
		{
			AttributeId: schema.EngineVolumeAttr,
			Value: &pb.AttrValueValue{
				Type:     pb.AttrAttributeType_INTEGER,
				Valid:    true,
				IntValue: 6000,
			},
		},
	}
}

func wheelValues(rearWidth int32) []*pb.AttrUserValue {
	return []*pb.AttrUserValue{
		{
			AttributeId: schema.FrontWheelTyreWidthAttr,
			Value: &pb.AttrValueValue{
				Type:     pb.AttrAttributeType_INTEGER,
				Valid:    true,
				IntValue: 175,
			},
		},
		{
			AttributeId: schema.FrontWheelTyreSeriesAttr,
			Value: &pb.AttrValueValue{
				Type:     pb.AttrAttributeType_INTEGER,
				Valid:    true,
				IntValue: 75,
			},
		},
		{
			AttributeId: schema.FrontWheelRadiusAttr,
			Value: &pb.AttrValueValue{
				Type:       pb.AttrAttributeType_FLOAT,
				Valid:      true,
				FloatValue: 15.5,
			},
		},
		{
			AttributeId: schema.RearWheelTyreWidthAttr,
			Value: &pb.AttrValueValue{
				Type:     pb.AttrAttributeType_INTEGER,
				Valid:    true,
				IntValue: rearWidth,
			},
		},
		{
			AttributeId: schema.RearWheelTyreSeriesAttr,
			Value: &pb.AttrValueValue{
				Type:     pb.AttrAttributeType_INTEGER,
				Valid:    true,
				IntValue: 75,
			},
		},
		{
			AttributeId: schema.RearWheelRadiusAttr,
			Value: &pb.AttrValueValue{
				Type:       pb.AttrAttributeType_FLOAT,
				Valid:      true,
				FloatValue: 15.5,
			},
		},
	}
}
