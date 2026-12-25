package autowp

import (
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/stretchr/testify/require"
)

func TestCopyrightNoticeFields(t *testing.T) {
	t.Parallel()

	notice := &pb.CopyrightNotice{
		Accurate:  true,
		GoodFaith: true,
		Capacity:  "agent",
		Kind:      "copyright",
		Name:      "   ",
		Material:  "picture 123",
		Details:   "\t",
		Email:     "Somebody <me@example.org>",
	}
	_, fields := copyrightMessage(notice)
	require.Len(t, fields, 4)

	notice.Appeal = true
	notice.Name = " Name "
	notice.Details = "Details"
	notice.Email = "me@example.org"
	message, fields := copyrightMessage(notice)
	require.Empty(t, fields)
	require.Contains(t, message, "Submitted by: Name <me@example.org>")

	notice.Appeal = false
	notice.Material = "https://example.org/picture/123"
	_, fields = copyrightMessage(notice)
	require.Empty(t, fields)
}

func TestNoticeDeterminesReportReason(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		kind   string
		appeal bool
		want   schema.ContentReportReason
	}{
		{"copyright", false, schema.ContentReportReasonCopyright},
		{"privacy", false, schema.ContentReportReasonPrivacy},
		{"trademark", false, schema.ContentReportReasonOther},
		{"other", false, schema.ContentReportReasonOther},
		{"copyright", true, schema.ContentReportReasonOther},
	} {
		reason, ok := reportReasonFromGRPC(&pb.CreateContentReportRequest{
			Reason: pb.ContentReportReason_CONTENT_REPORT_REASON_SPAM,
			Notice: &pb.CopyrightNotice{Kind: tc.kind, Appeal: tc.appeal},
		})
		require.True(t, ok)
		require.Equal(t, tc.want, reason)
	}
}
