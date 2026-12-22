package autowp

import (
	"strings"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestValidateResolution(t *testing.T) {
	t.Parallel()
	require.NoError(t, validateResolution(""))

	text := strings.Repeat("🚗", 2000)
	require.NoError(t, validateResolution(text))
	result := status.Convert(validateResolution(text + "!"))
	require.Equal(t, codes.InvalidArgument, result.Code())
	require.Len(t, result.Details(), 1)
	detail, ok := result.Details()[0].(*errdetails.BadRequest)
	require.True(t, ok)
	require.Len(t, detail.GetFieldViolations(), 1)
	require.Equal(t, "resolution", detail.GetFieldViolations()[0].GetField())
}

func TestReportFilters(t *testing.T) {
	t.Parallel()

	_, err := reportFilters(&pb.ContentReportsRequest{})
	require.NoError(t, err)
	_, err = reportFilters(&pb.ContentReportsRequest{Status: -1})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = reportFilters(&pb.ContentReportsRequest{EntityType: 99})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}
