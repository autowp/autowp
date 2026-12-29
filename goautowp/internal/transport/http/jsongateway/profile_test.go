package jsongateway_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/emptypb"
)

type profileUpdateRecorder struct {
	pb.UnimplementedUsersServer

	request *pb.UpdateUserRequest
}

func (s *profileUpdateRecorder) UpdateUser(_ context.Context, request *pb.UpdateUserRequest) (*emptypb.Empty, error) {
	s.request = request

	return &emptypb.Empty{}, nil
}

func TestProfileJSONPatchKeepsPreconditionOutsideMask(t *testing.T) {
	t.Parallel()

	mux := runtime.NewServeMux()
	server := &profileUpdateRecorder{}
	require.NoError(t, pb.RegisterUsersHandlerServer(t.Context(), mux, server))

	req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch,
		"/v3/users/23?expectedContactsRevision=0", strings.NewReader(`{"contactsPublic":false,"contacts":[]}`))
	req.Header.Set("Content-Type", "application/json")

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, req)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NotNil(t, server.request)
	require.EqualValues(t, 23, server.request.GetUser().GetId())
	require.NotNil(t, server.request.ExpectedContactsRevision)
	require.Zero(t, server.request.GetExpectedContactsRevision())
	require.ElementsMatch(t, []string{"contacts", "contacts_public"}, server.request.GetUpdateMask().GetPaths())
}

func TestEmptyUserJSON(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v3/users/23", nil)
	_, marshaler := runtime.MarshalerForRequest(runtime.NewServeMux(), request)
	actual, err := marshaler.Marshal(&pb.User{})
	require.NoError(t, err)

	expected, err := os.ReadFile("testdata/empty-user.json")
	require.NoError(t, err)
	require.JSONEq(t, string(expected), string(actual))
}
