package pictures

import (
	"math"
	"strings"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/users"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

func TestModerVoteRange(t *testing.T) {
	t.Parallel()

	for _, vote := range []int32{-1, 1} {
		result, violation := moderVote(vote)
		require.Nil(t, violation)
		require.Equal(t, vote, int32(result))
	}

	for _, vote := range []int32{math.MinInt32, -257, -2, 0, 2, 255, 257, math.MaxInt32} {
		_, violation := moderVote(vote)
		require.Equal(t, "vote", violation.GetField())
	}
}

func TestParseTakenDate(t *testing.T) {
	t.Parallel()

	for _, value := range []*date.Date{
		nil,
		{},
		{Year: 2020},
		{Year: 2020, Month: 2},
		{Month: 2, Day: 29},
		{Year: 2024, Month: 2, Day: 29},
		{Year: 9999, Month: 12, Day: 31},
	} {
		got, err := parseTakenDate(value)
		require.NoError(t, err)
		require.Equal(t, value.GetYear(), int32(got.year))
		require.Equal(t, value.GetMonth(), int32(got.month))
		require.Equal(t, value.GetDay(), int32(got.day))
	}

	for _, value := range []*date.Date{
		{Year: -1},
		{Year: 10000},
		{Year: 65537},
		{Month: -1},
		{Month: 13},
		{Month: 257},
		{Day: -1},
		{Day: 1},
		{Month: 1, Day: 257},
		{Year: 2023, Month: 2, Day: 29},
		{Month: 4, Day: 31},
	} {
		_, err := parseTakenDate(value)
		require.Equal(t, codes.InvalidArgument, status.Code(err), value)
	}
}

func TestPictureItemAreaRange(t *testing.T) {
	t.Parallel()

	const limit = math.MaxUint16

	area, err := pictureItemArea(&pb.PictureCrop{Left: limit, Top: 2, Width: 3, Height: 4})
	require.NoError(t, err)
	require.Equal(t, pictures.PictureItemArea{Left: limit, Top: 2, Width: 3, Height: 4}, area)
	area, err = pictureItemArea(&pb.PictureCrop{})
	require.NoError(t, err)
	require.Zero(t, area)

	for _, value := range []*pb.PictureCrop{
		{Left: limit + 1},
		{Top: limit + 1},
		{Width: limit + 1},
		{Height: math.MaxUint32},
	} {
		_, err = pictureItemArea(value)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestInvalidPictureNumbersBeforeMutation(t *testing.T) {
	t.Parallel()

	server := &Server{auth: &authn.Service{}}
	ctx := authn.WithUser(t.Context(), authn.User{UserID: 1, Roles: []string{users.RoleModer, users.RolePicturesModer}})
	_, err := server.CreateModerVoteTemplate(ctx, &pb.ModerVoteTemplate{Message: "template", Vote: 257})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = server.UpdateModerVote(
		ctx,
		&pb.UpdateModerVoteRequest{PictureId: 1, Reason: "reason", Vote: 255, Save: true},
	)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = server.UpdatePictureItem(ctx, &pb.UpdatePictureItemRequest{
		PictureItem: &pb.PictureItem{PictureId: 1, Crop: &pb.PictureCrop{Left: math.MaxUint16 + 1}},
		UpdateMask:  &fieldmaskpb.FieldMask{Paths: []string{"crop"}},
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	for _, path := range []string{"taken_date", "license"} {
		_, err = server.UpdatePicture(ctx, &pb.UpdatePictureRequest{
			Picture:    &pb.Picture{Id: 1, TakenDate: &date.Date{Year: 65537}, License: 65537},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"special_name", path}},
		})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}

func TestModeratorVoteReasonLength(t *testing.T) {
	t.Parallel()

	req := &pb.UpdateModerVoteRequest{Reason: strings.Repeat("я", 80)}
	problems, err := validateUpdateModerVoteRequest(req)
	require.NoError(t, err)
	require.Empty(t, problems)

	req.Reason += "я"
	problems, err = validateUpdateModerVoteRequest(req)
	require.NoError(t, err)
	require.Len(t, problems, 1)
}

func TestPictureUpdatePaths(t *testing.T) {
	t.Parallel()

	paths, err := pictureUpdatePaths(
		[]string{
			"crop.top",
			"crop.left",
			"crop.height",
			"crop.width",
			"point.latitude",
			"point.longitude",
			"taken_date.day",
			"taken_date.month",
			"taken_date.year",
			"special_name",
		},
	)
	require.NoError(t, err)
	require.Equal(t, []string{"crop", "point", "taken_date", "special_name"}, paths)

	for _, paths := range [][]string{nil, {"crop.width"}, {"point.longitude"}, {"taken_date.year"}, {"crop.invalid"}} {
		_, err := pictureUpdatePaths(paths)
		require.Equal(t, codes.InvalidArgument, status.Code(err), paths)
	}
}
