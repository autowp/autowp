package pictures

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"

	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/dbtx"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/users"
	"github.com/doug-martin/goqu/v9"
)

// ErrInvalidUploadItem indicates that the selected content object is missing or incompatible.
var ErrInvalidUploadItem = errors.New("select an existing catalogue item that can contain photos")

// ErrInvalidUploadAuthor indicates that the selected author is missing or incompatible.
var ErrInvalidUploadAuthor = errors.New("select an existing photo author")

var errMissingFilename = errors.New("picture filename has no usable name")

func transactionRepository(tx *goqu.TxDatabase) *Repository {
	db := dbtx.Database(tx)
	texts := textstorage.New(db)

	return &Repository{db: db, textStorageRepository: texts, complianceRepository: compliance.NewRepository(db, texts)}
}

type pictureUpload struct {
	award  comments.AwardComment
	notify func()
	dims   image.Config
	kind   string
	handle io.ReadSeeker
	size   int64
	opts   UploadOptions
	id     int64
}

func (u *pictureUpload) attach(ctx context.Context, tx *goqu.TxDatabase, imageID int) (string, error) {
	if u.opts.ReplacePictureID > 0 {
		var replaced bool

		found, err := tx.From(schema.PictureTable).Select(schema.PictureTableWasReplacedCol).
			Where(schema.PictureTableIDCol.Eq(u.opts.ReplacePictureID)).
			ForShare(goqu.Wait).ScanValContext(ctx, &replaced)
		if err != nil {
			return "", fmt.Errorf("check replacement target: %w", err)
		}

		if !found {
			return "", ErrReplacementTargetNotFound
		}

		if replaced {
			return "", ErrReplacementResolved
		}
	}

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

	if err := repo.processEXIF(ctx, id, u.kind, u.handle, u.size, u.opts.UserID); err != nil {
		return "", err
	}

	if submission := u.opts.Submission; submission != nil {
		if err := queuePictureRecipients(ctx, tx, id, schema.PictureStatusInbox); err != nil {
			return "", err
		}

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

		if submission.Comment != "" && u.award != nil {
			u.notify, err = u.award(ctx, tx, u.opts.UserID)
			if err != nil {
				return "", fmt.Errorf("award upload comment: %w", err)
			}
		}
	}

	u.id = id

	return pattern, nil
}
