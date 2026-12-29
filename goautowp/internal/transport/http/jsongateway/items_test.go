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

type itemUpdateRecorder struct {
	pb.UnimplementedItemsServer

	request *pb.UpdateItemRequest
}

func (s *itemUpdateRecorder) UpdateItem(_ context.Context, request *pb.UpdateItemRequest) (*emptypb.Empty, error) {
	s.request = request

	return &emptypb.Empty{}, nil
}

func TestItemJSONPatch(t *testing.T) {
	t.Parallel()

	mux := runtime.NewServeMux()
	server := &itemUpdateRecorder{}
	require.NoError(t, pb.RegisterItemsHandlerServer(t.Context(), mux, server))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch,
		"/v3/items/17?previousVehicleTypeIds=2&previousVehicleTypeIds=4", strings.NewReader(`{
			"today":false,"location":{"latitude":0,"longitude":34},"vehicleTypeIds":[],"produced":null
		}`))
	req.Header.Set("Content-Type", "application/json")

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, req)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.EqualValues(t, 17, server.request.GetItem().GetId())
	require.Equal(t, []int64{2, 4}, server.request.GetPreviousVehicleTypeIds())
	require.ElementsMatch(
		t,
		[]string{"today", "location.latitude", "location.longitude", "produced", "vehicle_type_ids"},
		server.request.GetUpdateMask().GetPaths(),
	)
	require.NotNil(t, server.request.GetItem().GetToday())
	require.False(t, server.request.GetItem().GetToday().GetValue())
	require.Nil(t, server.request.GetItem().GetProduced())
}

type itemChangesRecorder struct {
	pb.UnimplementedItemsServer

	links     *pb.SaveItemLinksRequest
	languages *pb.SaveItemLanguagesRequest
}

func (s *itemChangesRecorder) SaveItemLinks(
	_ context.Context,
	req *pb.SaveItemLinksRequest,
) (*pb.SaveItemLinksResponse, error) {
	s.links = req

	return &pb.SaveItemLinksResponse{}, nil
}

func (s *itemChangesRecorder) SaveItemLanguages(
	_ context.Context,
	req *pb.SaveItemLanguagesRequest,
) (*pb.SaveItemLanguagesResponse, error) {
	s.languages = req

	return &pb.SaveItemLanguagesResponse{}, nil
}

func TestItemBatchPatchBodies(t *testing.T) {
	t.Parallel()

	mux := runtime.NewServeMux()
	server := &itemChangesRecorder{}
	require.NoError(t, pb.RegisterItemsHandlerServer(t.Context(), mux, server))

	patch := func(path, body string) {
		t.Helper()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")

		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	}

	patch(
		"/v3/items/17/translations",
		`[{"previous":{"language":"ru","text":"старое"},"value":{"language":"ru","text":""}}]`,
	)
	require.EqualValues(t, 17, server.languages.GetItemId())
	require.Len(t, server.languages.GetChanges(), 1)
	require.Equal(t, "старое", server.languages.GetChanges()[0].GetPrevious().GetText())
	require.Equal(t, "ru", server.languages.GetChanges()[0].GetValue().GetLanguage())
	require.Empty(t, server.languages.GetChanges()[0].GetValue().GetText())

	patch("/v3/items/29/links", `[{"value":{"name":"new"}},{"previous":{"id":"9007199254740993"},"value":null}]`)
	require.EqualValues(t, 29, server.links.GetItemId())
	require.Len(t, server.links.GetChanges(), 2)
	require.Nil(t, server.links.GetChanges()[0].GetPrevious())
	require.Equal(t, "new", server.links.GetChanges()[0].GetValue().GetName())
	require.EqualValues(t, 9007199254740993, server.links.GetChanges()[1].GetPrevious().GetId())
	require.Nil(t, server.links.GetChanges()[1].GetValue())
}
