package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestCommentJSONEdit(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, testUsername, testPassword)
	require.NoError(t, err)

	authCtx := metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	comment, err := pb.NewCommentsClient(conn).Add(authCtx, &pb.AddCommentRequest{
		ItemId: 1, TypeId: pb.CommentsType_ARTICLES_TYPE_ID, Message: "original text",
	})
	require.NoError(t, err)
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	path := fmt.Sprintf("/api/v3/comments/%d", comment.GetId())
	patch := func(text, token string) int {
		req := httptest.NewRequestWithContext(ctx, http.MethodPatch, path, strings.NewReader(text))
		req.Header.Set("Content-Type", "application/json")

		if token != "" {
			req.Header.Set(authn.AuthorizationHeader, bearerPrefix+token)
		}

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		return rec.Code
	}

	const edit = `{"comment":{"text":"edited text"},"expectedText":"original text","updateMask":"text"}`
	require.Equal(t, http.StatusForbidden, patch(edit, ""))
	require.Equal(t, http.StatusOK, patch(edit, token.AccessToken))
	require.Equal(t, http.StatusConflict, patch(
		`{"comment":{"text":"late edit"},"expectedText":"original text","updateMask":"text"}`, token.AccessToken,
	))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("/api/v3/comments?itemId=1&typeId=ARTICLES_TYPE_ID&ids=%d&fields.text=true", comment.GetId()), nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))

	var messages pb.CommentMessages
	require.NoError(t, protojson.Unmarshal(rec.Body.Bytes(), &messages))
	require.Len(t, messages.GetItems(), 1)
	require.Equal(t, "edited text", messages.GetItems()[0].GetText())
}

func TestDiscussionJSONActions(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	router, err := cnt.PublicRouter(ctx)
	require.NoError(t, err)

	login := func(user, password string) string {
		t.Helper()

		token, loginErr := cnt.Keycloak().Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, user, password)
		require.NoError(t, loginErr)

		return token.AccessToken
	}
	author := login(testUsername, testPassword)
	moder := login(adminUsername, adminPassword)
	createTopic := func() int64 {
		t.Helper()

		topic, createErr := pb.NewForumsClient(conn).CreateTopic(
			metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+author),
			&pb.CreateTopicRequest{Topic: &pb.Topic{ThemeId: 2, Name: "REST discussion"}, Message: "First post"},
		)
		require.NoError(t, createErr)

		return topic.GetId()
	}
	source := createTopic()
	target := createTopic()
	send := func(method, path, body, token string, want int) []byte {
		t.Helper()

		req := httptest.NewRequestWithContext(ctx, method, "/api/v3/"+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}

		if token != "" {
			req.Header.Set(authn.AuthorizationHeader, bearerPrefix+token)
		}

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, want, rec.Code, "%s %s: %s", method, path, rec.Body.String())

		return rec.Body.Bytes()
	}

	payload := fmt.Sprintf(
		`{"itemId":"%d","typeId":"FORUMS_TYPE_ID","message":"reply","requestId":"%s"}`,
		source,
		uuid.NewString(),
	)
	first := send(http.MethodPost, "comments", payload, author, http.StatusOK)
	require.JSONEq(t, string(first), string(send(http.MethodPost, "comments", payload, author, http.StatusOK)))

	var added pb.AddCommentResponse
	require.NoError(t, protojson.Unmarshal(first, &added))
	require.Positive(t, added.GetId())
	comment := fmt.Sprintf("comments/%d", added.GetId())
	discussion := fmt.Sprintf("discussions/FORUMS_TYPE_ID/%d", source)

	send(http.MethodPut, discussion+"/subscription", "", "", http.StatusUnauthorized)
	send(http.MethodPut, discussion+"/subscription", "", author, http.StatusOK)
	send(
		http.MethodPut,
		discussion+"/read-position",
		fmt.Sprintf(`{"throughMessageId":"%d"}`, added.GetId()),
		author,
		http.StatusOK,
	)
	send(http.MethodDelete, discussion+"/subscription", "", author, http.StatusOK)

	for range 2 {
		vote := send(http.MethodPut, comment+"/votes/me", `{"vote":1}`, moder, http.StatusOK)
		require.JSONEq(t, `{"votes":1}`, string(vote))
	}

	move := fmt.Sprintf(`{"typeId":"FORUMS_TYPE_ID","itemId":"%d","expectedTopicId":"%d"}`, target, source)
	send(http.MethodPut, comment+"/discussion", move, author, http.StatusForbidden)
	send(http.MethodPut, comment+"/discussion", move, moder, http.StatusOK)
}
