package audit

import (
	"context"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
)

const DefaultLanguage = "en"

var errNoRowsReturned = errors.New("no rows returned")

type Event struct {
	UserID   int64
	Message  string
	Users    []int64
	Pictures []int64
	Items    []int64
}

type Recorder struct {
	db interface {
		Insert(table any) *goqu.InsertDataset
	}
}

func New(db *goqu.Database) *Recorder {
	return &Recorder{
		db: db,
	}
}

func (s *Recorder) Add(ctx context.Context, event Event) error {
	return s.add(context.WithoutCancel(ctx), event)
}

func AddTx(ctx context.Context, tx *goqu.TxDatabase, event Event) error {
	return (&Recorder{db: tx}).add(ctx, event)
}

func (s *Recorder) add(ctx context.Context, event Event) error {
	var rowID int64

	success, err := s.db.Insert(schema.LogEventTable).
		Rows(goqu.Record{
			schema.LogEventTableDescriptionColName: event.Message,
			schema.LogEventTableUserIDColName:      event.UserID,
			schema.LogEventTableCreatedAtColName:   goqu.Func("NOW"),
		}).
		Returning(schema.LogEventTableIDColName).
		Executor().ScanValContext(ctx, &rowID)
	if err != nil {
		return fmt.Errorf("audit.Add: scan result: %w", err)
	}

	if !success {
		return errNoRowsReturned
	}

	if err := s.addEventUsers(ctx, event, rowID); err != nil {
		return err
	}

	if len(event.Pictures) > 0 {
		event.Pictures = util.RemoveDuplicate(event.Pictures)

		rows := make([]any, len(event.Pictures))
		for idx, id := range event.Pictures {
			rows[idx] = goqu.Record{
				schema.LogEventPictureTableLogEventIDColName: rowID,
				schema.LogEventPictureTablePictureIDColName:  id,
			}
		}

		_, err = s.db.Insert(schema.LogEventPictureTable).
			Rows(rows...).
			Executor().
			ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("audit.Add: execute statement: %w", err)
		}
	}

	if len(event.Items) > 0 {
		event.Items = util.RemoveDuplicate(event.Items)

		rows := make([]any, len(event.Items))
		for idx, id := range event.Items {
			rows[idx] = goqu.Record{
				schema.LogEventItemTableLogEventIDColName: rowID,
				schema.LogEventItemTableItemIDColName:     id,
			}
		}

		_, err = s.db.Insert(schema.LogEventItemTable).Rows(rows...).Executor().ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("audit.Add: execute statement: %w", err)
		}
	}

	return nil
}

func (s *Recorder) addEventUsers(ctx context.Context, event Event, rowID int64) error {
	if len(event.Users) > 0 {
		event.Users = util.RemoveDuplicate(event.Users)

		rows := make([]any, len(event.Users))
		for idx, id := range event.Users {
			rows[idx] = goqu.Record{
				schema.LogEventUserTableLogEventIDColName: rowID,
				schema.LogEventUserTableUserIDColName:     id,
			}
		}

		_, err := s.db.Insert(schema.LogEventUserTable).Rows(rows...).Executor().ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("record event user: %w", err)
		}
	}

	return nil
}
