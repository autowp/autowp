package forums

import (
	"database/sql"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

func TestThemeTree(t *testing.T) {
	t.Parallel()

	rows := []*schema.ForumsThemeRow{
		{ID: 3, ParentID: sql.NullInt64{Int64: 2, Valid: true}},
		{ID: 1, DisableTopics: true},
		{ID: 2, ParentID: sql.NullInt64{Int64: 1, Valid: true}, DisableTopics: true},
	}
	root := themeTree(rows, &pb.ListThemesRequest{})
	require.Len(t, root, 1)
	require.Empty(t, root[0].GetSubthemes())

	summary := themeTree(rows, &pb.ListThemesRequest{IncludeSummary: true})
	require.Len(t, summary[0].GetSubthemes(), 1)
	require.Empty(t, summary[0].GetSubthemes()[0].GetSubthemes())

	tree := themeTree(rows, &pb.ListThemesRequest{Recursive: true})
	nested := tree[0].GetSubthemes()[0].GetSubthemes()
	require.Len(t, nested, 1)
	require.EqualValues(t, 3, nested[0].GetId())
}

func TestTopicChangeMask(t *testing.T) {
	t.Parallel()

	request := &pb.UpdateTopicRequest{ExpectedThemeId: 1, ExpectedStatus: "normal", Topic: &pb.Topic{Status: "closed"}}
	for _, paths := range [][]string{nil, {"name"}, {"status", "invalid"}} {
		request.UpdateMask = &fieldmaskpb.FieldMask{Paths: paths}
		_, err := topicChange(request)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}
