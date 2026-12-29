package integration

import (
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

func TestAddEmptyCommentShouldReturnError(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	_, token := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)

	_, err = client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&pb.AddCommentRequest{
			ItemId:             1,
			TypeId:             pb.CommentsType_ITEM_TYPE_ID,
			Message:            "",
			ModeratorAttention: true,
			ParentId:           0,
			Resolve:            false,
		},
	)
	require.Error(t, err)
}

func TestAddComment(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	_, token := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)

	authCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token)
	request := &pb.AddCommentRequest{
		RequestId: uuid.NewString(),
		ItemId:    1,
		TypeId:    pb.CommentsType_ARTICLES_TYPE_ID,
		Message:   "Test",
	}
	commentItem, err := client.Add(authCtx, request)
	require.NoError(t, err)
	replay, err := client.Add(authCtx, request)
	require.NoError(t, err)
	require.Equal(t, commentItem.GetId(), replay.GetId())

	r2, err := client.GetMessage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&pb.GetMessageRequest{
			Id: commentItem.GetId(),
			Fields: &pb.CommentMessageFields{
				Preview:  true,
				Route:    true,
				Text:     true,
				Vote:     true,
				UserVote: true,
				Replies:  true,
				Status:   true,
			},
		},
	)
	require.NoError(t, err)
	require.Equal(t, "Test", r2.GetText())

	authenticated := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token)
	_, err = client.GetCommentVotes(authenticated, &pb.GetCommentVotesRequest{CommentId: 0})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = client.GetCommentVotes(authenticated, &pb.GetCommentVotesRequest{CommentId: 9223372036854775807})
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = client.GetCommentVotes(authenticated, &pb.GetCommentVotesRequest{CommentId: r2.GetId()})
	require.NoError(t, err)

	r3, err := client.GetMessages(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&pb.GetMessagesRequest{
			Ids:       []int64{r2.GetId()},
			ItemId:    r2.GetItemId(),
			TypeId:    r2.GetTypeId(),
			ParentId:  0,
			NoParents: true,
			UserId:    r2.GetAuthorId(),
			Order:     1,
			Limit:     1,
			Page:      1,
			Fields: &pb.CommentMessageFields{
				Preview:  true,
				Route:    true,
				Text:     true,
				Vote:     true,
				UserVote: true,
				Replies:  true,
				Status:   true,
			},
		},
	)
	require.NoError(t, err)
	require.Len(t, r3.GetItems(), 1)
	require.Equal(t, r2.GetId(), r3.GetItems()[0].GetId())

	_, err = client.View(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&pb.CommentsViewRequest{
			ThroughMessageId: r2.GetId(),
			ItemId:           1,
			TypeId:           pb.CommentsType_ARTICLES_TYPE_ID,
		},
	)
	require.NoError(t, err)
}

//nolint:paralleltest // Observes shared reply notifications.
func TestCommentReplyNotificationShouldBeDelivered(t *testing.T) {
	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	user1ID, user1Token := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)
	_, user2Token := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	_, err = pb.NewUsersClient(conn).UpdateUser(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+user1Token),
		&pb.UpdateUserRequest{
			User:       &pb.User{Id: user1ID, Language: schema.EnglishLanguageCode},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"language"}},
		},
	)
	require.NoError(t, err)

	response, err := client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+user1Token),
		&pb.AddCommentRequest{
			ItemId:             1,
			TypeId:             pb.CommentsType_ARTICLES_TYPE_ID,
			Message:            "Root comment",
			ModeratorAttention: false,
			ParentId:           0,
			Resolve:            false,
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, response.GetId())

	response, err = client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+user2Token),
		&pb.AddCommentRequest{
			ItemId:             1,
			TypeId:             pb.CommentsType_ARTICLES_TYPE_ID,
			Message:            "Reply comment",
			ModeratorAttention: false,
			ParentId:           response.GetId(),
			Resolve:            false,
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, response.GetId())

	repo, err := cnt.CommentsRepository(ctx)
	require.NoError(t, err)
	require.NoError(t, repo.DeliverNotifications(ctx, response.GetId()))
	require.NoError(t, repo.DeliverNotifications(ctx, response.GetId()))

	messagesClient := pb.NewMessagingClient(conn)
	messages, err := messagesClient.GetMessages(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+user1Token),
		&pb.MessagingGetMessagesRequest{
			Folder: "system",
			Page:   1,
		},
	)
	require.NoError(t, err)
	require.Contains(t, messages.GetItems()[0].GetText(), "replies to you")
}

func TestSubscribeComment(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	_, userToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)

	authenticated := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken)
	_, err = client.View(ctx, &pb.CommentsViewRequest{ItemId: 1, TypeId: pb.CommentsType_ARTICLES_TYPE_ID})
	require.Equal(t, codes.Unauthenticated, status.Code(err))
	_, err = client.Subscribe(
		authenticated,
		&pb.CommentsSubscribeRequest{ItemId: -1, TypeId: pb.CommentsType_ARTICLES_TYPE_ID},
	)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = client.UnSubscribe(authenticated, &pb.CommentsUnSubscribeRequest{ItemId: 1})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = client.Subscribe(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.CommentsSubscribeRequest{
			ItemId: 1,
			TypeId: pb.CommentsType_ARTICLES_TYPE_ID,
		},
	)
	require.NoError(t, err)

	_, err = client.UnSubscribe(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.CommentsUnSubscribeRequest{
			ItemId: 1,
			TypeId: pb.CommentsType_ARTICLES_TYPE_ID,
		},
	)
	require.NoError(t, err)
}

func TestVoteComment(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	_, userToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	commentItem, err := client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.AddCommentRequest{
			ItemId:             1,
			TypeId:             pb.CommentsType_ARTICLES_TYPE_ID,
			Message:            "Test",
			ModeratorAttention: false,
			ParentId:           0,
			Resolve:            false,
		},
	)
	require.NoError(t, err)

	adminCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken)
	_, err = client.VoteComment(adminCtx, &pb.CommentsVoteCommentRequest{CommentId: commentItem.GetId()})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	// vote comment
	_, err = client.VoteComment(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.CommentsVoteCommentRequest{
			CommentId: commentItem.GetId(),
			Vote:      1,
		},
	)
	require.ErrorContains(t, err, "self-vote forbidden")

	_, err = client.VoteComment(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.CommentsVoteCommentRequest{
			CommentId: commentItem.GetId(),
			Vote:      1,
		},
	)
	require.NoError(t, err)

	// get comment votes
	_, err = client.GetCommentVotes(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.GetCommentVotesRequest{
			CommentId: commentItem.GetId(),
		},
	)
	require.NoError(t, err)

	negative, err := client.VoteComment(
		adminCtx,
		&pb.CommentsVoteCommentRequest{CommentId: commentItem.GetId(), Vote: -1},
	)
	require.NoError(t, err)
	require.EqualValues(t, -1, negative.GetVotes())

	// delete comment - author self-delete is covered by TestDeleteOwnComment; here a moderator
	// removes it so the comment survives as a tombstone for the vote/restore checks below.
	deletion, err := client.UpdateComment(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateCommentRequest{
			Comment:    &pb.CommentMessage{Id: commentItem.GetId(), Deleted: true},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"deleted"}},
		},
	)
	require.NoError(t, err)

	_, err = client.VoteComment(adminCtx, &pb.CommentsVoteCommentRequest{CommentId: commentItem.GetId(), Vote: 1})
	require.Equal(t, codes.NotFound, status.Code(err))

	deleted, err := client.GetMessage(adminCtx, &pb.GetMessageRequest{Id: commentItem.GetId()})
	require.NoError(t, err)
	require.NotNil(t, deleted.GetDeletedAt())
	require.Equal(t, deletion.GetDeletedAt().AsTime(), deleted.GetDeletedAt().AsTime())

	_, err = client.UpdateComment(adminCtx, &pb.UpdateCommentRequest{
		Comment:    &pb.CommentMessage{Id: commentItem.GetId()},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"deleted"}},
	})
	require.Equal(t, codes.Aborted, status.Code(err))

	// restore comment
	_, err = client.UpdateComment(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.UpdateCommentRequest{
			Comment:           &pb.CommentMessage{Id: commentItem.GetId(), Deleted: false},
			ExpectedDeletedAt: deletion.GetDeletedAt(),
			UpdateMask:        &fieldmaskpb.FieldMask{Paths: []string{"deleted"}},
		},
	)
	require.ErrorContains(t, err, "PermissionDenied")

	_, err = client.UpdateComment(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateCommentRequest{
			Comment:           &pb.CommentMessage{Id: commentItem.GetId(), Deleted: false},
			ExpectedDeletedAt: deletion.GetDeletedAt(),
			UpdateMask:        &fieldmaskpb.FieldMask{Paths: []string{"deleted"}},
		},
	)
	require.NoError(t, err)

	// move message
	_, err = client.MoveComment(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.CommentsMoveCommentRequest{
			ExpectedTopicId: 1,
			CommentId:       commentItem.GetId(),
			ItemId:          2,
			TypeId:          pb.CommentsType_ARTICLES_TYPE_ID,
		},
	)
	require.ErrorContains(t, err, "PermissionDenied")
}

func TestDeleteOwnComment(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	_, userToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)

	commentItem, err := client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.AddCommentRequest{
			ItemId:  1,
			TypeId:  pb.CommentsType_ARTICLES_TYPE_ID,
			Message: "to be removed by its author",
		},
	)
	require.NoError(t, err)

	// the author removes their own comment - no moderator role required
	_, err = client.UpdateComment(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.UpdateCommentRequest{
			Comment:    &pb.CommentMessage{Id: commentItem.GetId(), Deleted: true},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"deleted"}},
		},
	)
	require.NoError(t, err)

	// nothing hangs off it, so it is gone entirely
	_, err = client.GetMessage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.GetMessageRequest{Id: commentItem.GetId()},
	)
	require.Error(t, err)
}

func TestUpdateOwnComment(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	_, userToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)

	commentItem, err := client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.AddCommentRequest{
			ItemId:  1,
			TypeId:  pb.CommentsType_ARTICLES_TYPE_ID,
			Message: "first revision",
		},
	)
	require.NoError(t, err)

	authCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken)
	update := func(original, text string) *pb.UpdateCommentResponse {
		t.Helper()

		result, updateErr := client.UpdateComment(authCtx, &pb.UpdateCommentRequest{
			ExpectedTextRevision: util.TextRevision(
				original,
			),
			Comment:    &pb.CommentMessage{Id: commentItem.GetId(), Text: text},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"text"}},
		})
		require.NoError(t, updateErr)

		return result
	}
	silent := update("first revision", "  second revision  ")
	require.Equal(t, "second revision", silent.GetText())
	require.Nil(t, silent.GetUpdateTime())

	// Move the original post outside the silent edit window.
	_, err = goquDB.Update(schema.CommentMessageTable).Set(goqu.Record{
		schema.CommentMessageTableDatetimeColName: time.Now().Add(-time.Hour),
	}).Where(schema.CommentMessageTableIDCol.Eq(commentItem.GetId())).Executor().ExecContext(ctx)
	require.NoError(t, err)

	require.Nil(t, update("first revision", "second revision").GetUpdateTime())

	stale := &pb.UpdateCommentRequest{
		ExpectedTextRevision: util.TextRevision("first revision"),
		Comment:              &pb.CommentMessage{Id: commentItem.GetId(), Text: "stale"},
		UpdateMask:           &fieldmaskpb.FieldMask{Paths: []string{"text"}},
	}
	_, err = client.UpdateComment(authCtx, stale)
	require.Equal(t, codes.Aborted, status.Code(err))

	stale.UpdateMask.Paths = []string{"text", "other"}
	_, err = client.UpdateComment(authCtx, stale)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	edited := update("second revision", "  third revision  ")
	require.Equal(t, "third revision", edited.GetText())
	require.NotNil(t, edited.GetUpdateTime())

	msg, err := client.GetMessage(authCtx, &pb.GetMessageRequest{
		Id: commentItem.GetId(), Fields: &pb.CommentMessageFields{Text: true},
	})
	require.NoError(t, err)
	require.Equal(t, edited.GetText(), msg.GetText())
	require.Equal(t, edited.GetUpdateTime().AsTime(), msg.GetUpdateTime().AsTime())
}

func TestCompleteComment(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	_, userToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	commentItem, err := client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.AddCommentRequest{
			ItemId:             1,
			TypeId:             pb.CommentsType_ARTICLES_TYPE_ID,
			Message:            "Test",
			ModeratorAttention: true,
			ParentId:           0,
			Resolve:            false,
		},
	)
	require.NoError(t, err)

	_, err = client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.AddCommentRequest{
			ItemId:             1,
			TypeId:             pb.CommentsType_ARTICLES_TYPE_ID,
			Message:            "Test",
			ModeratorAttention: true,
			Resolve:            true,
			ParentId:           commentItem.GetId(),
		},
	)
	require.NoError(t, err)
}

func TestMessagesByUserIdentity(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	_, token := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	result, err := client.GetMessages(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&pb.GetMessagesRequest{UserIdentity: "missing-identity-for-comments"},
	)
	require.NoError(t, err)
	require.Empty(t, result.GetItems())
	require.Zero(t, result.GetPaginator().GetTotalItemCount())
}

//nolint:paralleltest // Moves comments between shared topics.
func TestMoveComment(t *testing.T) {
	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	forumsClient := pb.NewForumsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	_, userToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	topic, err := forumsClient.CreateTopic(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.CreateTopicRequest{
			Topic: &pb.Topic{
				ThemeId:      2,
				Name:         "Topic name",
				Subscription: true,
			},
			Message:            "Test message",
			ModeratorAttention: false,
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, topic)

	commentItem, err := client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.AddCommentRequest{
			ItemId:             topic.GetId(),
			TypeId:             pb.CommentsType_FORUMS_TYPE_ID,
			Message:            "Test",
			ModeratorAttention: false,
			ParentId:           0,
			Resolve:            false,
		},
	)
	require.NoError(t, err)

	_, err = client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.AddCommentRequest{
			ItemId:             topic.GetId(),
			TypeId:             pb.CommentsType_FORUMS_TYPE_ID,
			Message:            "Test",
			ModeratorAttention: false,
			ParentId:           commentItem.GetId(),
			Resolve:            false,
		},
	)
	require.NoError(t, err)

	topic2, err := forumsClient.CreateTopic(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.CreateTopicRequest{
			Message:            "Test 2 message",
			ModeratorAttention: false,
			Topic: &pb.Topic{
				ThemeId:      2,
				Name:         "Topic 2 name",
				Subscription: true,
			},
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, topic)

	_, err = client.MoveComment(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.CommentsMoveCommentRequest{
			ExpectedTopicId: topic.GetId(),
			CommentId:       commentItem.GetId(),
			ItemId:          topic2.GetId(),
			TypeId:          pb.CommentsType_FORUMS_TYPE_ID,
		},
	)
	require.NoError(t, err)
}

func TestAddCommentOfUnexpectedItemType(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	_, userToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)

	_, err = client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.AddCommentRequest{
			ItemId:             1,
			TypeId:             6,
			Message:            "Test",
			ModeratorAttention: false,
			ParentId:           0,
			Resolve:            false,
		},
	)
	require.Error(t, err)
}

func TestAddCommentToDeletedOrNotExistentParent(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewCommentsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	_, userToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)
	_, adminToken := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		adminUsername,
		adminPassword,
	)

	response, err := client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+userToken),
		&pb.AddCommentRequest{
			ItemId:             1,
			TypeId:             pb.CommentsType_ARTICLES_TYPE_ID,
			Message:            "Root comment",
			ModeratorAttention: false,
			ParentId:           0,
			Resolve:            false,
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, response.GetId())

	// delete comment
	_, err = client.UpdateComment(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.UpdateCommentRequest{
			Comment:    &pb.CommentMessage{Id: response.GetId(), Deleted: true},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"deleted"}},
		},
	)
	require.NoError(t, err)

	// reply to deleted comment
	_, err = client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.AddCommentRequest{
			ItemId:             1,
			TypeId:             pb.CommentsType_ARTICLES_TYPE_ID,
			Message:            "Reply comment",
			ModeratorAttention: false,
			ParentId:           response.GetId(),
			Resolve:            false,
		},
	)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))

	// reply to non-existent comment
	_, err = client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.AddCommentRequest{
			ItemId:             1,
			TypeId:             pb.CommentsType_ARTICLES_TYPE_ID,
			Message:            "Reply comment",
			ModeratorAttention: false,
			ParentId:           9999999999,
			Resolve:            false,
		},
	)
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = client.Add(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken),
		&pb.AddCommentRequest{ItemId: 1, TypeId: pb.CommentsType_ARTICLES_TYPE_ID, Message: "invalid", ParentId: -1},
	)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestNegativeMessageFilters(t *testing.T) {
	t.Parallel()

	server := pb.NewCommentsClient(conn)
	for _, request := range []*pb.GetMessagesRequest{
		{ItemId: 1, Limit: 501}, {ItemId: -1}, {UserId: -1}, {ItemId: 1, ParentId: -1}, {UserId: 1, PicturesOfItemId: -1},
	} {
		_, err := server.GetMessages(t.Context(), request)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}
}
