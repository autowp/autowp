package integration

import (
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestTimezones(t *testing.T) {
	t.Parallel()

	grpcClient := pb.NewAutowpClient(conn)

	res, err := grpcClient.GetTimezones(t.Context(), &emptypb.Empty{})
	require.NoError(t, err)
	require.NotEmpty(t, res)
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
