package integration

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestTimezones(t *testing.T) {
	t.Parallel()

	grpcClient := pb.NewAutowpClient(conn)

	res, err := grpcClient.GetTimezones(t.Context(), &emptypb.Empty{})
	require.NoError(t, err)
	require.NotEmpty(t, res.GetTimezones())

	router, err := cnt.PublicRouter(t.Context())
	require.NoError(t, err)

	httpResponse := httptest.NewRecorder()
	router.ServeHTTP(
		httpResponse,
		httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v3/timezones", nil),
	)
	require.Equal(t, http.StatusOK, httpResponse.Code)

	var zones pb.Timezones
	require.NoError(t, protojson.Unmarshal(httpResponse.Body.Bytes(), &zones))
	require.Equal(t, res.GetTimezones(), zones.GetTimezones())
}

func TestFeedbackValidation(t *testing.T) {
	t.Parallel()

	client := pb.NewAutowpClient(conn)

	for _, tc := range []struct {
		name     string
		feedback *pb.Feedback
		field    string
	}{
		{"no body", nil, "feedback"},
		{"empty values", &pb.Feedback{}, "name"},
		{"empty name", &pb.Feedback{Email: "test@example.com", Message: "message"}, "name"},
		{"empty email", &pb.Feedback{Name: "user", Message: "message"}, "email"},
		{"empty message", &pb.Feedback{Name: "user", Email: "test@example.com"}, "message"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := client.CreateFeedback(t.Context(), &pb.CreateFeedbackRequest{Feedback: tc.feedback})
			result := status.Convert(err)
			require.Equal(t, codes.InvalidArgument, result.Code())
			require.Len(t, result.Details(), 1)
			details, ok := result.Details()[0].(*errdetails.BadRequest)
			require.True(t, ok)
			require.NotEmpty(t, details.GetFieldViolations())
			require.Equal(t, tc.field, details.GetFieldViolations()[0].GetField())
		})
	}
}

func TestGuestReportRetries(t *testing.T) {
	t.Parallel()

	client := pb.NewAutowpClient(conn)
	db, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	for _, kind := range []pb.ContentReportEntityType{
		pb.ContentReportEntityType_CONTENT_REPORT_ENTITY_TYPE_COMMENT,
		pb.ContentReportEntityType_CONTENT_REPORT_ENTITY_TYPE_PICTURE,
	} {
		request := &pb.CreateContentReportRequest{
			RequestId:  uuid.NewString(),
			EntityType: kind,
			EntityId:   1,
			Message:    "guest report",
			Reason:     pb.ContentReportReason_CONTENT_REPORT_REASON_SPAM,
		}
		where := schema.ContentReportTableRequestIDCol.Eq(request.GetRequestId())

		t.Cleanup(func() {
			_, err := db.Delete(schema.ContentReportTable).Where(where).Executor().Exec()
			require.NoError(t, err)
		})

		for range 2 {
			_, err := client.CreateContentReport(t.Context(), request)
			require.NoError(t, err)
		}

		count, err := db.From(schema.ContentReportTable).Where(where).CountContext(t.Context())
		require.NoError(t, err)
		require.EqualValues(t, 1, count)
	}
}

func TestOpenReportFromAnotherTab(t *testing.T) {
	t.Parallel()
	token, err := cnt.Keycloak().
		Login(t.Context(), keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)
	ctx := metadata.AppendToOutgoingContext(t.Context(), authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)

	client := pb.NewAutowpClient(conn)
	key := uuid.NewString()
	request := &pb.CreateContentReportRequest{
		RequestId:  key,
		EntityType: pb.ContentReportEntityType_CONTENT_REPORT_ENTITY_TYPE_PICTURE,
		EntityId:   1,
		Message:    "Report from another tab " + key,
		Reason:     pb.ContentReportReason_CONTENT_REPORT_REASON_SPAM,
	}

	t.Cleanup(func() {
		_, err := db.Delete(schema.ContentReportTable).
			Where(schema.ContentReportTableRequestIDCol.Eq(key)).
			Executor().
			Exec()
		require.NoError(t, err)
	})

	_, err = client.CreateContentReport(ctx, request)
	require.NoError(t, err)

	request.RequestId = uuid.NewString()
	_, err = client.CreateContentReport(ctx, request)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))

	request.RequestId = key
	request.Message += " changed"
	_, err = client.CreateContentReport(ctx, request)
	require.Equal(t, codes.AlreadyExists, status.Code(err))
}
