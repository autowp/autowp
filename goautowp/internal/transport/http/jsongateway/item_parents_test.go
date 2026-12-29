package jsongateway_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/util"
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

func TestItemParentJSONPatchBindsIDsAndTranslationRevision(t *testing.T) {
	t.Parallel()

	mux := runtime.NewServeMux()
	server := &parentUpdateRecorder{}
	require.NoError(t, pb.RegisterItemsHandlerServer(t.Context(), mux, server))

	revision := util.TextRevision("Прежнее")
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch,
		"/v3/items/17/parents/29?expectedRevisions%5Btranslations.ru%5D="+revision,
		strings.NewReader(`{"translations":[{"language":"ru","name":""}]}`))
	req.Header.Set("Content-Type", "application/json")

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, req)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.EqualValues(t, 17, server.request.GetItemParent().GetItemId())
	require.EqualValues(t, 29, server.request.GetItemParent().GetParentId())
	require.Equal(t, []string{"translations"}, server.request.GetUpdateMask().GetPaths())
	require.Len(t, server.request.GetItemParent().GetTranslations(), 1)
	require.Empty(t, server.request.GetItemParent().GetTranslations()[0].GetName())
	require.Nil(t, server.request.GetPrevious())
	require.Equal(t, map[string]string{"translations.ru": revision}, server.request.GetExpectedRevisions())
}
