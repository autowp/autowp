package votings

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/doug-martin/goqu/v9"
)

var ErrInvalidVariants = errors.New("invalid voting variants")

type Repository struct {
	db *goqu.Database
}

// NewRepository constructor.
func NewRepository(db *goqu.Database) *Repository {
	return &Repository{
		db: db,
	}
}

type Voting struct {
	schema.VotingRow

	CanVote  bool
	MaxVotes int32
}

type VotingVariant struct {
	schema.VotingVariantRow

	Percent float32
	IsMax   bool
	IsMin   bool
}

func (s *Repository) Voting(
	ctx context.Context,
	id int32,
	userID int64,
) (*Voting, []*VotingVariant, error) {
	var st Voting

	success, err := s.db.Select(schema.VotingTableIDCol, schema.VotingTableNameCol, schema.VotingTableTextCol,
		schema.VotingTableMultivariantCol, schema.VotingTableBeginDateCol, schema.VotingTableEndDateCol).
		From(schema.VotingTable).
		Where(schema.VotingTableIDCol.Eq(id)).
		ScanStructContext(ctx, &st)
	if err != nil {
		return nil, nil, fmt.Errorf("votings.Voting: scan result: %w", err)
	}

	if !success {
		return nil, nil, sql.ErrNoRows
	}

	var vvRows []*VotingVariant

	err = s.db.Select(schema.VotingVariantTableIDCol, schema.VotingVariantTableNameCol,
		schema.VotingVariantTableTextCol, schema.VotingVariantTableVotesCol).
		From(schema.VotingVariantTable).
		Where(schema.VotingVariantTableVotingIDCol.Eq(st.ID)).
		Order(schema.VotingVariantTablePositionCol.Asc()).
		ScanStructsContext(ctx, &vvRows)
	if err != nil {
		return nil, nil, fmt.Errorf("votings.Voting: scan rows: %w", err)
	}

	var (
		maxVotes int32
		minVotes int32 = math.MaxInt32
	)

	for _, vvRow := range vvRows {
		if vvRow.Votes > maxVotes {
			maxVotes = vvRow.Votes
		}

		if vvRow.Votes < minVotes {
			minVotes = vvRow.Votes
		}
	}

	const maxPercents = 100

	var minVotesPercent float32
	if maxVotes > 0 {
		minVotesPercent = float32(math.Ceil(maxPercents * float64(minVotes) / float64(maxVotes)))
	}

	for _, variant := range vvRows {
		if maxVotes > 0 {
			variant.Percent = maxPercents * float32(variant.Votes) / float32(maxVotes)
			variant.IsMax = variant.Percent >= maxPercents-1
			variant.IsMin = variant.Percent <= minVotesPercent
		}
	}

	st.MaxVotes = maxVotes

	st.CanVote, err = canVote(ctx, s.db.From(schema.VotingVariantVoteTable), &st.VotingRow, userID)
	if err != nil {
		return nil, nil, err
	}

	return &st, vvRows, nil
}

func (s *Repository) Votes(ctx context.Context, id int32) ([]int64, error) {
	var ids []int64

	err := s.db.Select(schema.VotingVariantVoteTableUserIDCol).
		From(schema.VotingVariantVoteTable).
		Where(schema.VotingVariantVoteTableVotingVariantIDCol.Eq(id)).
		ScanValsContext(ctx, &ids)

	return ids, errutil.Wrap(err, "votings.Votes: scan rows")
}

func (s *Repository) Vote(
	ctx context.Context,
	id int32,
	variantIDs []int32,
	userID int64,
) (bool, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return false, fmt.Errorf("begin poll vote: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Serialize ballots before checking prior votes. A single ballot can span several variant rows.
	var voting schema.VotingRow

	found, err := tx.Select(schema.VotingTableIDCol, schema.VotingTableMultivariantCol,
		schema.VotingTableBeginDateCol, schema.VotingTableEndDateCol).From(schema.VotingTable).
		Where(schema.VotingTableIDCol.Eq(id)).ForUpdate(goqu.Wait).ScanStructContext(ctx, &voting)
	if err != nil {
		return false, fmt.Errorf("lock poll: %w", err)
	}

	if !found {
		return false, sql.ErrNoRows
	}

	allowed, err := canVote(ctx, tx.From(schema.VotingVariantVoteTable), &voting, userID)
	if err != nil || !allowed {
		return false, err
	}

	if err := saveBallot(ctx, tx, voting, variantIDs, userID); err != nil {
		return false, err
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit poll vote: %w", err)
	}

	return true, nil
}

func saveBallot(ctx context.Context, tx *goqu.TxDatabase, voting schema.VotingRow, ids []int32, userID int64) error {
	if len(ids) == 0 || (!voting.Multivariant && len(ids) != 1) {
		return ErrInvalidVariants
	}

	var valid []int32

	err := tx.Select(schema.VotingVariantTableIDCol).From(schema.VotingVariantTable).
		Where(schema.VotingVariantTableVotingIDCol.Eq(voting.ID), schema.VotingVariantTableIDCol.In(ids)).
		Order(schema.VotingVariantTableIDCol.Asc()).ForUpdate(goqu.Wait).ScanValsContext(ctx, &valid)
	if err != nil {
		return fmt.Errorf("lock poll variants: %w", err)
	}
	// Each matching row is unique, so duplicates and foreign IDs both invalidate the entire ballot.
	if len(valid) != len(ids) {
		return ErrInvalidVariants
	}

	rows := make([]goqu.Record, len(valid))
	for idx, id := range valid {
		rows[idx] = goqu.Record{
			schema.VotingVariantVoteTableVotingVariantIDColName: id,
			schema.VotingVariantVoteTableUserIDColName:          userID,
			schema.VotingVariantVoteTableTimestampColName:       schema.Now(),
		}
	}

	if _, err := tx.Insert(schema.VotingVariantVoteTable).Rows(rows).Executor().ExecContext(ctx); err != nil {
		return fmt.Errorf("insert poll votes: %w", err)
	}

	if err := updateVariantVotesCount(ctx, tx, valid); err != nil {
		return err
	}

	return updateVotingVotesCount(ctx, tx, voting.ID)
}

func canVote(ctx context.Context, votes *goqu.SelectDataset, voting *schema.VotingRow, userID int64) (bool, error) {
	if userID == 0 || voting == nil {
		return false, nil
	}

	now := time.Now()

	if voting.BeginDate.After(now) {
		return false, nil
	}

	if voting.EndDate.Before(now) {
		return false, nil
	}

	var exists bool

	success, err := votes.Select(goqu.V(true)).
		Join(schema.VotingVariantTable, goqu.On(
			schema.VotingVariantVoteTableVotingVariantIDCol.Eq(schema.VotingVariantTableIDCol),
		)).
		Where(
			schema.VotingVariantTableVotingIDCol.Eq(voting.ID),
			schema.VotingVariantVoteTableUserIDCol.Eq(userID),
		).
		Limit(1).ScanValContext(ctx, &exists)

	return !success, errutil.Wrap(err, "votings.canVote: scan result")
}

func updateVariantVotesCount(ctx context.Context, tx *goqu.TxDatabase, variantIDs []int32) error {
	_, err := tx.Update(schema.VotingVariantTable).
		Set(goqu.Record{
			schema.VotingVariantTableVotesColName: tx.Select(goqu.COUNT(goqu.Star())).
				From(schema.VotingVariantVoteTable).
				Where(schema.VotingVariantVoteTableVotingVariantIDCol.Eq(schema.VotingVariantTableIDCol)),
		}).
		Where(schema.VotingVariantTableIDCol.In(variantIDs)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "votings.updateVariantVotesCount: execute statement")
}

func updateVotingVotesCount(ctx context.Context, tx *goqu.TxDatabase, votingID int32) error {
	_, err := tx.Update(schema.VotingTable).Set(goqu.Record{
		schema.VotingTableVotesColName: tx.Select(goqu.COUNT(goqu.DISTINCT(schema.VotingVariantVoteTableUserIDCol))).
			From(schema.VotingVariantVoteTable).
			Join(schema.VotingVariantTable, goqu.On(
				schema.VotingVariantVoteTableVotingVariantIDCol.Eq(schema.VotingVariantTableIDCol),
			)).
			Where(schema.VotingVariantTableVotingIDCol.Eq(schema.VotingTableIDCol)),
	}).Where(schema.VotingTableIDCol.Eq(votingID)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "votings.updateVotingVotesCount: execute statement")
}
