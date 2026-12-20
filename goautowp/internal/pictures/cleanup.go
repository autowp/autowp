package pictures

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/jobqueue"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	cleanupEXIF       = "exif"
	cleanupCopyrights = "copyrights"
	cleanupComments   = "comments"
	cleanupPoll       = 5 * time.Second
	cleanupTimeout    = 5 * time.Minute
	cleanupAttempts   = 3
)

var errInvalidCleanup = errors.New("invalid author cleanup job")

type cleanupTask struct {
	ObjectionID int64  `db:"objection_id" json:"objection_id"`
	Kind        string `db:"kind"         json:"kind"`
	PictureID   int64  `db:"picture_id"   json:"picture_id,omitempty"`
}

func enqueueCleanup(ctx context.Context, tx *goqu.TxDatabase, objection int64, ids []int64) error {
	rows := make([]any, 0, len(ids)+2)
	for _, kind := range []string{cleanupCopyrights, cleanupComments} {
		rows = append(rows, goqu.Record{
			schema.AuthorCleanupTableObjectionIDColName: objection,
			schema.AuthorCleanupTableKindColName:        kind,
			schema.AuthorCleanupTablePictureIDColName:   nil,
		})
	}

	for _, id := range ids {
		rows = append(rows, exifCleanupRecord(objection, id))
	}

	_, err := tx.Insert(schema.AuthorCleanupTable).Rows(rows...).Executor().ExecContext(ctx)

	return errutil.Wrap(err, "save pending author cleanup messages")
}

func exifCleanupRecord(objection, id int64) goqu.Record {
	return goqu.Record{
		schema.AuthorCleanupTableObjectionIDColName: objection,
		schema.AuthorCleanupTableKindColName:        cleanupEXIF,
		schema.AuthorCleanupTablePictureIDColName:   id,
	}
}

type CleanupWorker struct {
	Pictures *Repository
	Comments *comments.Repository
	Queue    string
}

func (w CleanupWorker) Run(ctx context.Context, publish bool) {
	for ctx.Err() == nil {
		err := w.connect(ctx, publish)
		if ctx.Err() != nil {
			return
		}

		logging.Errorf("author cleanup disconnected (publisher=%t): %v", publish, err)

		select {
		case <-ctx.Done():
			return
		case <-time.After(cleanupPoll):
		}
	}
}

func (w CleanupWorker) connect(ctx context.Context, publish bool) error {
	conn, err := util.DialRabbitMQ(ctx, w.Pictures.rabbitMQ)
	if err != nil {
		return fmt.Errorf("dial author cleanup: %w", err)
	}
	defer util.Close(conn)

	if !publish {
		return errutil.Wrap(jobqueue.Consume(ctx, conn, w.Queue, 0, w.handle), "consume author cleanup")
	}

	sender, err := jobqueue.NewPublisher(conn, w.Queue)
	if err != nil {
		return fmt.Errorf("open author cleanup publisher: %w", err)
	}
	defer util.Close(sender)

	for ctx.Err() == nil {
		sent, err := w.Pictures.publishCleanup(ctx, sender.Publish)
		if err != nil {
			return err
		}

		if !sent {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(cleanupPoll):
			}
		}
	}

	return nil
}

// Lock only the pending message while awaiting the broker confirmation. A crash
// after confirmation can cause redelivery, so all handlers must be idempotent.
func (s *Repository) publishCleanup(ctx context.Context, send func(context.Context, []byte) error) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin cleanup publish: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var row struct {
		ID          int64         `db:"id"`
		ObjectionID int64         `db:"objection_id"`
		Kind        string        `db:"kind"`
		PictureID   sql.NullInt64 `db:"picture_id"`
	}

	found, err := tx.From(schema.AuthorCleanupTable).Order(schema.AuthorCleanupTableIDCol.Asc()).
		Limit(1).ForUpdate(goqu.SkipLocked).ScanStructContext(ctx, &row)
	if err != nil {
		return false, fmt.Errorf("claim author cleanup: %w", err)
	}

	if !found {
		return false, nil
	}

	body, err := json.Marshal(cleanupTask{ObjectionID: row.ObjectionID, Kind: row.Kind, PictureID: row.PictureID.Int64})
	if err != nil {
		return false, fmt.Errorf("encode author cleanup: %w", err)
	}

	if err := send(ctx, body); err != nil {
		return false, fmt.Errorf("send author cleanup: %w", err)
	}

	_, err = tx.Delete(schema.AuthorCleanupTable).
		Where(schema.AuthorCleanupTableIDCol.Eq(row.ID)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return false, fmt.Errorf("remove published task: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit published task: %w", err)
	}

	return true, nil
}

func (w CleanupWorker) handle(ctx context.Context, msg amqp.Delivery) error {
	var task cleanupTask
	if msg.ContentType != "application/json" || json.Unmarshal(msg.Body, &task) != nil || task.ObjectionID <= 0 {
		return errInvalidCleanup
	}

	var err error

	for attempt := range cleanupAttempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return fmt.Errorf("cleanup canceled: %w", ctx.Err())
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}

		attemptCtx, cancel := context.WithTimeout(ctx, cleanupTimeout)
		err = w.process(attemptCtx, task)

		cancel()

		if err == nil || errors.Is(err, errInvalidCleanup) {
			return err
		}
	}

	return fmt.Errorf("cleanup %s for objection %d picture %d: %w", task.Kind, task.ObjectionID, task.PictureID, err)
}

func (w CleanupWorker) process(ctx context.Context, task cleanupTask) error {
	repo := w.Pictures

	names, err := repo.complianceRepository.Names(ctx, task.ObjectionID)
	if err != nil {
		return fmt.Errorf("load suppression names: %w", err)
	}

	if len(names) == 0 {
		return nil
	}

	var search []string
	for _, name := range names {
		search = append(search, compliance.NamePermutations(name)...)
	}

	search = dedupeNames(search)

	switch task.Kind {
	case cleanupEXIF:
		if task.PictureID <= 0 {
			return errInvalidCleanup
		}

		return repo.cleanAuthorEXIF(ctx, task, search)
	case cleanupCopyrights:
		return w.recordMentions(
			ctx,
			task.ObjectionID,
			search,
			schema.GdprObjectionCleanupCandidateEntityTypeCopyrightsTextPicture,
			repo.FindPicturesWithCopyrightsTextContaining,
		)
	case cleanupComments:
		return w.recordMentions(
			ctx,
			task.ObjectionID,
			search,
			schema.GdprObjectionCleanupCandidateEntityTypeComment,
			w.Comments.FindCommentsContaining,
		)
	default:
		return errInvalidCleanup
	}
}

const mentionBatchSize = 500

func (w CleanupWorker) recordMentions(
	ctx context.Context,
	objection int64,
	names []string,
	kind schema.GdprObjectionCleanupCandidateEntityType,
	find func(context.Context, []string, int64, uint) ([]int64, error),
) error {
	var after int64
	for {
		ids, err := find(ctx, names, after, mentionBatchSize)
		if err != nil {
			return fmt.Errorf("find author mentions: %w", err)
		}

		if err := w.Pictures.complianceRepository.AddCleanupCandidates(ctx, objection, kind, ids); err != nil {
			return fmt.Errorf("record author mentions: %w", err)
		}

		if len(ids) < mentionBatchSize {
			return nil
		}

		after = ids[len(ids)-1]
	}
}

func (s *Repository) cleanAuthorEXIF(ctx context.Context, task cleanupTask, names []string) error {
	var imageID int

	found, err := s.db.Select(schema.PictureTableImageIDCol).From(schema.PictureTable).
		Where(schema.PictureTableIDCol.Eq(task.PictureID), schema.PictureTableImageIDCol.IsNotNull()).
		ScanValContext(ctx, &imageID)
	if err != nil {
		return fmt.Errorf("find credited image: %w", err)
	}

	if !found {
		return nil
	}

	matched, err := s.imageStorage.StripEXIFIfContains(ctx, imageID, names)
	if err != nil {
		return fmt.Errorf("strip author EXIF: %w", err)
	}

	if matched {
		if err := s.queueCommittedImage(ctx, task.PictureID, imageID); err != nil {
			logging.Warnf("queue edited picture %d: %s", task.PictureID, err)
		}
	}

	return nil
}
