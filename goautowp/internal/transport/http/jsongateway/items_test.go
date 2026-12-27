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
