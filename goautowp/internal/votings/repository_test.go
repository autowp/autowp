package votings

import (
	"testing"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/testutil"
	"github.com/stretchr/testify/require"
)

func pollFixture(t *testing.T) *Repository {
	t.Helper()
	db, pool, _ := testutil.NewPostgres(t, "../..")
	_, err := pool.ExecContext(t.Context(), `
 CREATE TEMP TABLE voting (LIKE public.voting INCLUDING ALL);
 CREATE TEMP TABLE voting_variant (LIKE public.voting_variant INCLUDING ALL);
 CREATE TEMP TABLE voting_variant_vote (LIKE public.voting_variant_vote INCLUDING ALL);
 INSERT INTO voting(id,name,multivariant,begin_date,end_date) VALUES
 (1,'single',false,now()-interval '1 hour',now()+interval '1 hour'),
 (2,'multi',true,now()-interval '1 hour',now()+interval '1 hour'),
 (3,'closed',false,now()-interval '2 hours',now()-interval '1 hour'),
 (4,'future',false,now()+interval '1 hour',now()+interval '2 hours');
 INSERT INTO voting_variant(id,voting_id,name,position) VALUES
 (10,1,'A',1),(11,1,'B',2),(20,2,'A',1),(21,2,'B',2),(30,3,'A',1),(40,4,'A',1);`)
	require.NoError(t, err)

	return NewRepository(db)
}

func TestBallotValidation(t *testing.T) {
	t.Parallel()
	repo := pollFixture(t)

	ctx := t.Context()
	for _, test := range []struct {
		id  int32
		ids []int32
	}{
		{1, nil}, {1, []int32{10, 11}}, {1, []int32{20}}, {2, []int32{20, 20}}, {2, []int32{20, 11}}, {2, []int32{20, 99}},
	} {
		accepted, err := repo.Vote(ctx, test.id, test.ids, 7)
		require.ErrorIs(t, err, ErrInvalidVariants)
		require.False(t, accepted)
	}

	for _, test := range []struct {
		id   int32
		user int64
	}{{3, 7}, {4, 7}, {1, 0}} {
		accepted, err := repo.Vote(ctx, test.id, []int32{test.id * 10}, test.user)
		require.NoError(t, err)
		require.False(t, accepted)
	}

	count, err := repo.db.From(schema.VotingVariantVoteTable).CountContext(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

func TestBallotCounts(t *testing.T) {
	t.Parallel()
	repo := pollFixture(t)
	ctx := t.Context()
	accepted, err := repo.Vote(ctx, 1, []int32{10}, 7)
	require.NoError(t, err)
	require.True(t, accepted)
	accepted, err = repo.Vote(ctx, 1, []int32{11}, 7)
	require.NoError(t, err)
	require.False(t, accepted)
	accepted, err = repo.Vote(ctx, 2, []int32{21, 20}, 7)
	require.NoError(t, err)
	require.True(t, accepted)
	accepted, err = repo.Vote(ctx, 2, []int32{21}, 8)
	require.NoError(t, err)
	require.True(t, accepted)

	poll, variants, err := repo.Voting(ctx, 2, 7)
	require.NoError(t, err)
	require.False(t, poll.CanVote)
	require.Len(t, variants, 2)
	require.EqualValues(t, 1, variants[0].Votes)
	require.EqualValues(t, 2, variants[1].Votes)

	var voters int

	ok, err := repo.db.From(schema.VotingTable).Select(schema.VotingTable.Col(schema.VotingTableVotesColName)).
		Where(schema.VotingTableIDCol.Eq(2)).ScanValContext(ctx, &voters)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, 2, voters)
}

func TestBallotRollback(t *testing.T) {
	t.Parallel()
	repo := pollFixture(t)
	ctx := t.Context()
	_, err := repo.db.ExecContext(ctx, "ALTER TABLE pg_temp.voting ADD CONSTRAINT fail_recount CHECK(votes=0)")
	require.NoError(t, err)
	accepted, err := repo.Vote(ctx, 2, []int32{20, 21}, 7)
	require.ErrorContains(t, err, "fail_recount")
	require.False(t, accepted)

	poll, variants, err := repo.Voting(ctx, 2, 7)
	require.NoError(t, err)
	require.True(t, poll.CanVote)

	for _, variant := range variants {
		require.Zero(t, variant.Votes)
	}
}
