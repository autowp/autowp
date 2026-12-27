package jsongateway_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/emptypb"
)

type picturesRecorder struct {
	pb.UnimplementedPicturesServer

	link   *pb.UpdatePictureItemRequest
	photo  *pb.UpdatePictureRequest
	lookup *pb.PicturesRequest
}

func (s *picturesRecorder) GetPicture(_ context.Context, req *pb.PicturesRequest) (*pb.Picture, error) {
	s.lookup = req

	return &pb.Picture{}, nil
}

func (s *picturesRecorder) UpdatePicture(_ context.Context, req *pb.UpdatePictureRequest) (*emptypb.Empty, error) {
	s.photo = req

	return &emptypb.Empty{}, nil
}

func (s *picturesRecorder) UpdatePictureItem(
	_ context.Context,
	req *pb.UpdatePictureItemRequest,
) (*emptypb.Empty, error) {
	s.link = req

	return &emptypb.Empty{}, nil
}

func TestPictureJSONBindings(t *testing.T) {
	t.Parallel()

	mux := runtime.NewServeMux()
	server := &picturesRecorder{}
	require.NoError(t, pb.RegisterPicturesHandlerServer(t.Context(), mux, server))

	send := func(method, path, body string) {
		t.Helper()

		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")

		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	}

	send(http.MethodGet, "/v3/pictures/25?fields.nameHtml=true", "")
	require.EqualValues(t, 25, server.lookup.GetOptions().GetId())
	require.True(t, server.lookup.GetFields().GetNameHtml())

	send(http.MethodPost, "/v3/pictures/lookup",
		`{"options":{"identity":"a+b","statuses":[1,2],"replacePicture":{}},"fields":{"pictureModerVotes":true}}`)
	require.Equal(t, "a+b", server.lookup.GetOptions().GetIdentity())
	require.Len(t, server.lookup.GetOptions().GetStatuses(), 2)
	require.NotNil(t, server.lookup.GetOptions().GetReplacePicture())
	require.True(t, server.lookup.GetFields().GetPictureModerVotes())

	send(http.MethodPatch, "/v3/pictures/25", `{"point":null}`)
	require.EqualValues(t, 25, server.photo.GetPicture().GetId())
	require.Nil(t, server.photo.GetPicture().GetPoint())
	require.Equal(t, []string{"point"}, server.photo.GetUpdateMask().GetPaths())

	send(http.MethodPatch, "/v3/pictures/25", `{"sourceUrl":"","point":{"latitude":0,"longitude":0}}`)
	require.ElementsMatch(
		t,
		[]string{"source_url", "point.latitude", "point.longitude"},
		server.photo.GetUpdateMask().GetPaths(),
	)
	require.NotNil(t, server.photo.GetPicture().GetPoint())

	send(
		http.MethodPatch,
		"/v3/pictures/25/items/PICTURE_ITEM_CONTENT/42?expectedPerspectiveId=5",
		`{"perspectiveId":0}`,
	)
	require.Equal(t, []string{"perspective_id"}, server.link.GetUpdateMask().GetPaths())
	require.EqualValues(t, 5, server.link.GetExpectedPerspectiveId())

	send(http.MethodPatch, "/v3/pictures/25/items/PICTURE_ITEM_CONTENT/42?expectedCrop.left=0",
		`{"crop":{"left":2,"top":0,"width":80,"height":60}}`)

	link := server.link.GetPictureItem()
	require.EqualValues(t, 25, link.GetPictureId())
	require.EqualValues(t, 42, link.GetItemId())
	require.Equal(t, pb.PictureItemType_PICTURE_ITEM_CONTENT, link.GetType())
	require.NotNil(t, server.link.GetExpectedCrop())
	require.EqualValues(t, 80, link.GetCrop().GetWidth())
	require.Equal(
		t,
		[]string{"crop.height", "crop.left", "crop.top", "crop.width"},
		server.link.GetUpdateMask().GetPaths(),
	)
}
