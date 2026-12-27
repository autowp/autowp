package items

import (
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/users"
	grpclogging "github.com/grpc-ecosystem/go-grpc-middleware/v2/interceptors/logging"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestValidateItemMaskedFields(t *testing.T) {
	t.Parallel()

	item := &pb.Item{
		ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE,
		Name:       "  Example    car  ", Body: "  unused  ", BeginMonth: 13, EndMonth: 14,
		EndYear: 2001, Today: wrapperspb.Bool(true),
	}
	violations, err := validateItem(t.Context(), item, nil, []string{"name", "today", "begin_month", "end_month"}, nil)
	require.NoError(t, err)
	require.Equal(t, "Example car", item.GetName())
	require.Equal(t, "  unused  ", item.GetBody())
	require.False(t, item.GetToday().GetValue())
	require.Len(t, violations, 2)
	require.Equal(t, "begin_month", violations[0].GetField())
	require.Equal(t, "end_month", violations[1].GetField())
}

func TestValidateItemEmptyMask(t *testing.T) {
	t.Parallel()

	item := &pb.Item{ItemTypeId: pb.ItemType_ITEM_TYPE_VEHICLE, Name: "  untouched ", BeginMonth: 13}
	violations, err := validateItem(t.Context(), item, nil, []string{}, nil)
	require.NoError(t, err)
	require.Empty(t, violations)
	require.Equal(t, "  untouched ", item.GetName())
}

func TestValidateItemModelYearRange(t *testing.T) {
	t.Parallel()

	item := &pb.Item{
		ItemTypeId:     pb.ItemType_ITEM_TYPE_VEHICLE,
		BeginModelYear: 2005, EndModelYear: 2004,
		BeginModelYearFraction: " ½ ", EndModelYearFraction: " ¼ ",
	}
	mask := []string{beginModelYearField, beginModelYearFractionField, endModelYearField}
	violations, err := validateItem(t.Context(), item, nil, mask, nil)
	require.NoError(t, err)
	require.Len(t, violations, 2)
	require.Equal(t, beginModelYearField, violations[0].GetField())
	require.Equal(t, endModelYearField, violations[1].GetField())
	require.Equal(t, "½", item.GetBeginModelYearFraction())
	require.Equal(t, " ¼ ", item.GetEndModelYearFraction())
}

func TestParentPatchPermissions(t *testing.T) {
	t.Parallel()

	server := &Server{contentLanguages: []string{"fr"}}
	req := &pb.UpdateItemParentRequest{
		ItemParent: &pb.ItemParent{
			ItemId:       1,
			ParentId:     2,
			Translations: []*pb.ItemParentLanguage{{Language: "fr", Name: "Nom"}},
		},
		Previous:   &pb.ItemParent{ItemId: 1, ParentId: 2, Translations: []*pb.ItemParentLanguage{{Language: "fr"}}},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"translations"}},
	}
	_, err := server.parentPatch(req, []string{users.RoleModer})
	require.NoError(t, err)
	_, err = server.parentPatch(req, []string{users.RoleCarsModer})
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	req.UpdateMask.Paths = append(req.UpdateMask.Paths, "type")
	_, err = server.parentPatch(req, []string{users.RoleModer})
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = server.parentPatch(req, []string{users.RoleModer, users.RoleCarsModer})
	require.NoError(t, err)
}

func TestGetItemParentsDenialLogFields(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		fields *pb.ItemParentFields
		want   grpclogging.Fields
	}{
		{"missing scope", nil, grpclogging.Fields{"denial_reason", "missing_item_scope"}},
		{
			"item inbox", &pb.ItemParentFields{Item: &pb.ItemFields{InboxPicturesCount: true}},
			grpclogging.Fields{"denial_reason", "moderator_fields_requested", "requested_field", "inbox_pictures_count"},
		},
		{
			"parent attentions", &pb.ItemParentFields{Parent: &pb.ItemFields{CommentsAttentionsCount: true}},
			grpclogging.Fields{"denial_reason", "moderator_fields_requested", "requested_field", "comments_attentions_count"},
		},
		{
			"parent metadata", &pb.ItemParentFields{Parent: &pb.ItemFields{Meta: true}},
			grpclogging.Fields{"denial_reason", "moderator_fields_requested", "requested_field", "meta"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx := grpclogging.InjectFields(auth.WithUser(t.Context(), auth.User{}), nil)
			server := &Server{auth: &auth.Service{}}
			_, err := server.GetItemParents(ctx, &pb.ItemParentsRequest{Fields: tc.fields})
			require.Equal(t, codes.PermissionDenied, status.Code(err))
			require.Equal(t, "permission denied", status.Convert(err).Message())
			require.Equal(t, tc.want, grpclogging.ExtractFields(ctx))
		})
	}
}

func TestItemLocationUpdateMask(t *testing.T) {
	t.Parallel()

	mask, err := itemUpdateMask(
		&fieldmaskpb.FieldMask{Paths: []string{"name", "location.longitude", "location.latitude"}},
	)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"name", "location"}, mask.GetPaths())

	_, err = itemUpdateMask(&fieldmaskpb.FieldMask{Paths: []string{"location.latitude"}})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}
