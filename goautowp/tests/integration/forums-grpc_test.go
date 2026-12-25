package integration

import (
	"testing"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

func TestGetThemes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewForumsClient(conn)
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

	themes, err := client.ListThemes(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&pb.ListThemesRequest{},
	)
	require.NoError(t, err)
	require.NotEmpty(t, themes.GetItems())
}

func TestGetTheme(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewForumsClient(conn)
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

	theme, err := client.GetTheme(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&pb.GetThemeRequest{Id: 2},
	)
	require.NoError(t, err)
	require.NotEmpty(t, theme)
	require.NotEmpty(t, theme.GetId())
	require.NotEmpty(t, theme.GetName())
}

//nolint:paralleltest // Checks shared forum ordering.
func TestGetLastTopicAndLastMessage(t *testing.T) {
	ctx := t.Context()

	client := pb.NewForumsClient(conn)
	cfg := cnt.Config()

	goquDB, err := cnt.GoquDB(t.Context())
	require.NoError(t, err)

	userID, token := testutil.UserWithCleanHistory(
		t,
		conn,
		cfg.Keycloak,
		goquDB,
		testUsername,
		testPassword,
	)

	authCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token)
	request := &pb.CreateTopicRequest{
		RequestId: uuid.NewString(),
		Message:   "Test message",
		Topic:     &pb.Topic{ThemeId: 2, Name: "Topic name", Subscription: true},
	}
	topicID, err := client.CreateTopic(authCtx, request)
	require.NoError(t, err)
	replay, err := client.CreateTopic(authCtx, request)
	require.NoError(t, err)
	require.Equal(t, topicID.GetId(), replay.GetId())

	topic, err := client.GetLastTopic(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&pb.GetThemeRequest{Id: 2},
	)
	require.NoError(t, err)
	require.NotEmpty(t, topic)

	message, err := client.GetLastMessage(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&pb.GetTopicRequest{Id: topic.GetId()},
	)
	require.NoError(t, err)
	require.NotEmpty(t, message)
	require.Equal(t, topic.GetId(), message.GetItemId())
	require.Equal(t, pb.CommentsType_FORUMS_TYPE_ID, message.GetTypeId())
	require.Equal(t, userID, message.GetAuthorId())
	require.NotNil(t, message.GetCreateTime())

	topics, err := client.ListTopics(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&pb.ListTopicsRequest{ThemeId: 2, Page: 1, IncludeLastMessage: true},
	)
	require.NoError(t, err)
	require.NotEmpty(t, topics.GetItems())
	require.Equal(t, message.GetId(), topics.GetItems()[0].GetLastMessage().GetId())

	themes, err := client.ListThemes(ctx, &pb.ListThemesRequest{IncludeSummary: true})
	require.NoError(t, err)
	require.NotEmpty(t, themes.GetItems())

	_, err = client.ListTopics(ctx, &pb.ListTopicsRequest{ThemeId: -1})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestGetUserSummary(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewForumsClient(conn)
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

	_, err = client.GetUserSummary(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&emptypb.Empty{},
	)
	require.NoError(t, err)
}

func TestUpdateTopicStatus(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	client := pb.NewForumsClient(conn)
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

	kc := cnt.Keycloak()

	adminToken, err := kc.Login(
		ctx,
		keycloakClientID,
		"",
		cfg.Keycloak.Realm,
		adminUsername,
		adminPassword,
	)
	require.NoError(t, err)
	require.NotNil(t, adminToken)

	topic, err := client.CreateTopic(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token),
		&pb.CreateTopicRequest{
			Message:            "Test message",
			ModeratorAttention: false,
			Topic: &pb.Topic{
				ThemeId:      2,
				Name:         "Topic name",
				Subscription: true,
			},
		},
	)
	require.NoError(t, err)
	require.NotEmpty(t, topic)

	_, err = client.UpdateTopic(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken.AccessToken),
		&pb.UpdateTopicRequest{
			ExpectedThemeId: 2, ExpectedStatus: "normal",
			Topic:      &pb.Topic{Id: topic.GetId(), ThemeId: 1, Status: "invalid"},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"theme_id", "status"}},
		},
	)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = client.UpdateTopic(
		metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+adminToken.AccessToken),
		&pb.UpdateTopicRequest{
			ExpectedThemeId: 2, ExpectedStatus: "normal",
			Topic:      &pb.Topic{Id: 999999999, ThemeId: 2},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"theme_id"}},
		},
	)
	require.Equal(t, codes.NotFound, status.Code(err))

	var themeID int64

	found, err := goquDB.Select(schema.ForumsTopicsTableThemeIDCol).From(schema.ForumsTopicsTable).
		Where(schema.ForumsTopicsTableIDCol.Eq(topic.GetId())).ScanValContext(ctx, &themeID)
	require.NoError(t, err)
	require.True(t, found)
	require.EqualValues(t, 2, themeID)

	_, err = client.UpdateTopic(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.UpdateTopicRequest{
			ExpectedThemeId: 2, ExpectedStatus: "normal",
			Topic:      &pb.Topic{Id: topic.GetId(), Status: "closed"},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"status"}},
		},
	)
	require.NoError(t, err)

	_, err = client.UpdateTopic(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.UpdateTopicRequest{
			ExpectedThemeId: 2, ExpectedStatus: "closed",
			Topic:      &pb.Topic{Id: topic.GetId(), Status: "normal"},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"status"}},
		},
	)
	require.NoError(t, err)

	_, err = client.UpdateTopic(
		metadata.AppendToOutgoingContext(
			ctx,
			authn.AuthorizationHeader,
			bearerPrefix+adminToken.AccessToken,
		),
		&pb.UpdateTopicRequest{
			ExpectedThemeId: 2, ExpectedStatus: "normal",
			Topic:      &pb.Topic{Id: topic.GetId(), Status: "deleted"},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"status"}},
		},
	)
	require.NoError(t, err)
}

func TestForumLookupIDs(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	client := pb.NewForumsClient(conn)

	for _, id := range []int64{-1, 0} {
		theme := &pb.GetThemeRequest{Id: id}
		topic := &pb.GetTopicRequest{Id: id}
		_, err := client.GetTheme(ctx, theme)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = client.GetLastTopic(ctx, theme)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = client.GetTopic(ctx, topic)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		_, err = client.GetLastMessage(ctx, topic)
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	}

	const missingID = 2147483647

	_, err := client.ListTopics(ctx, &pb.ListTopicsRequest{ThemeId: missingID})
	require.Equal(t, codes.NotFound, status.Code(err))
	_, err = client.ListThemes(ctx, &pb.ListThemesRequest{ThemeId: missingID})
	require.Equal(t, codes.NotFound, status.Code(err))
}
