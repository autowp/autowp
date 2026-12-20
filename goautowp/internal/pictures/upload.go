package pictures

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"io"

	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/users"
	"github.com/doug-martin/goqu/v9"
)

var (
	errNestedPictureTx = errors.New("cannot start another transaction inside a picture transaction")
	errMissingFilename = errors.New("picture filename has no usable name")
)

// Adapt goqu's transaction to existing query builders that take *goqu.Database.
// Never fall back to another connection for a nested transaction.
type pictureTxDB struct{ goqu.SQLTx }

func (pictureTxDB) Begin() (*sql.Tx, error) { return nil, errNestedPictureTx }
func (pictureTxDB) BeginTx(context.Context, *sql.TxOptions) (*sql.Tx, error) {
	return nil, errNestedPictureTx
}

func transactionRepository(tx *goqu.TxDatabase) *Repository {
	db := goqu.New(tx.Dialect(), pictureTxDB{SQLTx: tx.Tx})
	texts := textstorage.New(db)

	return &Repository{db: db, textStorageRepository: texts, complianceRepository: compliance.NewRepository(db, texts)}
}

type pictureUpload struct {
	dims   image.Config
	kind   string
	handle io.ReadSeeker
	size   int64
	opts   UploadOptions
	id     int64
}

func (u *pictureUpload) attach(ctx context.Context, tx *goqu.TxDatabase, imageID int) (string, error) {
	repo := transactionRepository(tx)

	id, err := repo.insertUpload(ctx, imageID, u)
	if err != nil {
		return "", err
	}

	if err := repo.attachPictureItems(ctx, id, u.opts); err != nil {
		return "", err
	}

	pattern, err := repo.FileNamePattern(ctx, id)
	if err != nil {
		return "", err
	}

	if _, err := u.handle.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("rewind picture for EXIF: %w", err)
	}

	if err := repo.processEXIF(ctx, id, u.kind, u.handle, u.size, u.opts.UserID, u.opts.AuthorID > 0); err != nil {
		return "", err
	}

	if submission := u.opts.Submission; submission != nil {
		if err := users.IncrementUploadsTx(ctx, tx, u.opts.UserID); err != nil {
			return "", fmt.Errorf("count upload: %w", err)
		}

		err := comments.SubscribeUploaderTx(
			ctx,
			tx,
			comments.AddOptions{
				UserID:     u.opts.UserID,
				ItemID:     id,
				Message:    submission.Comment,
				RemoteAddr: u.opts.RemoteAddr,
			},
		)
		if err != nil {
			return "", fmt.Errorf("save upload discussion: %w", err)
		}
	}

	u.id = id

	return pattern, nil
}
