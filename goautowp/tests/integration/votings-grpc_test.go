package integration

import (
	"database/sql"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestVotingsServiceRegistration(t *testing.T) {
	t.Parallel()

	client := pb.NewVotingsClient(conn)
	_, err := client.GetVoting(t.Context(), &pb.VotingRequest{Id: -1})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = client.Vote(t.Context(), &pb.CreateVoteRequest{
		Vote: &pb.Vote{Id: -1, VotingVariantVoteIds: []int32{-1}},
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = client.Vote(t.Context(), &pb.CreateVoteRequest{Vote: &pb.Vote{Id: math.MaxInt32}})
	require.Equal(t, codes.PermissionDenied, status.Code(err))

	_, err = client.GetVotingVariantVotes(t.Context(), &pb.VotingRequest{Id: -1})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestConcurrentPollBallots(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	token, err := cnt.Keycloak().
		Login(ctx, keycloakClientID, "", cnt.Config().Keycloak.Realm, adminUsername, adminPassword)
	require.NoError(t, err)

	ctx = metadata.AppendToOutgoingContext(ctx, authn.AuthorizationHeader, bearerPrefix+token.AccessToken)
	db, err := cnt.GoquDB(ctx)
	require.NoError(t, err)

	var id int32

	found, err := db.Insert(schema.VotingTable).
		Rows(schema.VotingRow{
			Name:      "Concurrent ballots",
			Text:      sql.NullString{String: "Choose one option", Valid: true},
			BeginDate: time.Now().Add(-time.Hour), EndDate: time.Now().Add(time.Hour),
		}).
		Returning(schema.VotingTableIDCol).
		Executor().
		ScanValContext(ctx, &id)
	require.NoError(t, err)
	require.True(t, found)

	client := pb.NewVotingsClient(conn)
	emptyPoll, err := client.GetVoting(ctx, &pb.VotingRequest{Id: id})
	require.NoError(t, err)
	require.Empty(t, emptyPoll.GetVariants())
	require.False(t, emptyPoll.GetCanVote())

	var ids []int32

	err = db.Insert(schema.VotingVariantTable).
		Cols(
			schema.VotingVariantTableVotingIDCol.GetCol(),
			schema.VotingVariantTableNameCol.GetCol(),
			schema.VotingVariantTablePositionCol.GetCol(),
		).
		Vals(goqu.Vals{id, "A", 1}, goqu.Vals{id, "B", 2}).
		Returning(schema.VotingVariantTableIDCol).
		Executor().
		ScanValsContext(ctx, &ids)
	require.NoError(t, err)

	require.Len(t, ids, 2)
	defer func() {
		_, err := db.Delete(schema.VotingVariantVoteTable).
			Where(schema.VotingVariantVoteTableVotingVariantIDCol.In(ids)).
			Executor().
			ExecContext(ctx)
		require.NoError(t, err)
		_, err = db.Delete(schema.VotingVariantTable).
			Where(schema.VotingVariantTableVotingIDCol.Eq(id)).
			Executor().
			ExecContext(ctx)
		require.NoError(t, err)
		_, err = db.Delete(schema.VotingTable).Where(schema.VotingTableIDCol.Eq(id)).Executor().ExecContext(ctx)
		require.NoError(t, err)
	}()

	variant := &pb.VotingRequest{Id: ids[0]}
	empty, err := client.GetVotingVariantVotes(ctx, variant)
	require.NoError(t, err)
	require.Empty(t, empty.GetUserIds())

	variant.AfterUserId = -1
	_, err = client.GetVotingVariantVotes(ctx, variant)
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	request := &pb.VotingRequest{Id: id}
	guest, err := client.GetVoting(t.Context(), request)
	require.NoError(t, err)
	require.False(t, guest.GetCanVote())
	require.Equal(t, "Choose one option", guest.GetText())

	poll, err := client.GetVoting(ctx, request)
	require.NoError(t, err)
	require.True(t, poll.GetCanVote())

	_, err = client.Vote(ctx, &pb.CreateVoteRequest{Vote: &pb.Vote{Id: id, VotingVariantVoteIds: ids}})
	require.Equal(t, codes.InvalidArgument, status.Code(err))

	start := make(chan struct{})
	done := make(chan codes.Code, 2)

	for _, variant := range ids {
		go func() {
			<-start

			_, voteErr := client.Vote(
				ctx,
				&pb.CreateVoteRequest{Vote: &pb.Vote{Id: id, VotingVariantVoteIds: []int32{variant}}},
			)
			done <- status.Code(voteErr)
		}()
	}

	close(start)
	require.ElementsMatch(t, []codes.Code{codes.OK, codes.PermissionDenied}, []codes.Code{<-done, <-done})

	poll, err = client.GetVoting(ctx, request)
	require.NoError(t, err)
	require.False(t, poll.GetCanVote())
	require.Len(t, poll.GetVariants(), 2)
	require.EqualValues(t, 1, poll.GetVariants()[0].GetVotes()+poll.GetVariants()[1].GetVotes())

	checkVotingJSON(t, token.AccessToken, poll)
}

func checkVotingJSON(t *testing.T, token string, poll *pb.Voting) {
	t.Helper()

	router, err := cnt.PublicRouter(t.Context())
	require.NoError(t, err)

	call := func(method, path, body, accessToken string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")

		if accessToken != "" {
			req.Header.Set("Authorization", bearerPrefix+accessToken)
		}

		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)

		return res
	}

	path := fmt.Sprintf("/api/v3/votings/%d", poll.GetId())
	read := call(http.MethodGet, path, "", token)
	require.Equal(t, http.StatusOK, read.Code)
	require.Equal(t, "private, no-store", read.Header().Get("Cache-Control"))
	require.Contains(t, read.Body.String(), "Choose one option")

	for _, variant := range poll.GetVariants() {
		if variant.GetVotes() == 0 {
			continue
		}

		body := fmt.Sprintf(`{"votingVariantVoteIds":[%d]}`, variant.GetId())
		require.Equal(t, http.StatusForbidden, call(http.MethodPost, path+"/votes", body, "").Code)
		require.Equal(t, http.StatusOK, call(http.MethodPost, path+"/votes", body, token).Code)

		voters := fmt.Sprintf("/api/v3/voting-variants/%d/voters", variant.GetId())
		response := call(http.MethodGet, voters, "", "")
		require.Equal(t, http.StatusOK, response.Code)

		var votes pb.VotingVariantVotes
		require.NoError(t, protojson.Unmarshal(response.Body.Bytes(), &votes))
		require.Len(t, votes.GetUserIds(), 1)

		response = call(http.MethodGet, fmt.Sprintf("%s?afterUserId=%d", voters, votes.GetUserIds()[0]), "", "")
		require.Equal(t, http.StatusOK, response.Code)
		require.NoError(t, protojson.Unmarshal(response.Body.Bytes(), &votes))
		require.Empty(t, votes.GetUserIds())
	}
}
