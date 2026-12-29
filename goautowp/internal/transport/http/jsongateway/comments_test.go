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

type commentUpdateRecorder struct {
	pb.UnimplementedCommentsServer

	request *pb.UpdateCommentRequest
}

func (s *commentUpdateRecorder) UpdateComment(
	_ context.Context,
	req *pb.UpdateCommentRequest,
) (*pb.UpdateCommentResponse, error) {
	s.request = req

	return &pb.UpdateCommentResponse{}, nil
}

func TestCommentJSONPatch(t *testing.T) {
	t.Parallel()

	mux := runtime.NewServeMux()
	server := &commentUpdateRecorder{}
	require.NoError(t, pb.RegisterCommentsHandlerServer(t.Context(), mux, server))

	patch := func(query, body string) {
		t.Helper()
		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPatch,
			"/v3/comments/17?"+query,
			strings.NewReader(body),
		)
		req.Header.Set("Content-Type", "application/json")

		response := httptest.NewRecorder()
		mux.ServeHTTP(response, req)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		require.EqualValues(t, 17, server.request.GetComment().GetId())
	}

	revision := util.TextRevision("Прежний текст")
	patch("expectedTextRevision="+revision, `{"text":"Новый текст"}`)
	require.Equal(t, []string{"text"}, server.request.GetUpdateMask().GetPaths())
	require.Equal(t, revision, server.request.GetExpectedTextRevision())
	require.Equal(t, "Новый текст", server.request.GetComment().GetText())

	patch("expectedDeletedAt=2026-01-02T03:04:05.123456Z", `{"deleted":false}`)
	require.Equal(t, []string{"deleted"}, server.request.GetUpdateMask().GetPaths())
	require.False(t, server.request.GetComment().GetDeleted())
	require.EqualValues(t, 123456000, server.request.GetExpectedDeletedAt().GetNanos())
}
