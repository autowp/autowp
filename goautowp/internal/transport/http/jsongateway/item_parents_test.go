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
)

type parentUpdateRecorder struct {
	pb.UnimplementedItemsServer

	request *pb.UpdateItemParentRequest
}

func (s *parentUpdateRecorder) UpdateItemParent(
	_ context.Context, request *pb.UpdateItemParentRequest,
) (*pb.UpdateItemParentResponse, error) {
	s.request = request

	return &pb.UpdateItemParentResponse{ItemParent: request.GetItemParent()}, nil
}

func TestItemParentJSONPatchBindsIDsAndPreservesOriginalTranslation(t *testing.T) {
	t.Parallel()

	mux := runtime.NewServeMux()
	server := &parentUpdateRecorder{}
	require.NoError(t, pb.RegisterItemsHandlerServer(t.Context(), mux, server))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch,
		"/v3/items/17/parents/29", strings.NewReader(`{
			"itemParent":{"translations":[{"language":"ru","name":""}]},
			"previous":{"itemId":"17","parentId":"29","translations":[{"language":"ru","name":"Прежнее"}]},
			"updateMask":"translations"
		}`))
	req.Header.Set("Content-Type", "application/json")

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, req)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.EqualValues(t, 17, server.request.GetItemParent().GetItemId())
	require.EqualValues(t, 29, server.request.GetItemParent().GetParentId())
	require.Equal(t, []string{"translations"}, server.request.GetUpdateMask().GetPaths())
	require.Len(t, server.request.GetItemParent().GetTranslations(), 1)
	require.Empty(t, server.request.GetItemParent().GetTranslations()[0].GetName())
	require.Len(t, server.request.GetPrevious().GetTranslations(), 1)
	require.Equal(t, "Прежнее", server.request.GetPrevious().GetTranslations()[0].GetName())
}
