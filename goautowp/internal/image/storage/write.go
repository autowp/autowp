package storage

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/doug-martin/goqu/v9"
	"github.com/lib/pq"
)

type AttachImage func(context.Context, *goqu.TxDatabase, int) (string, error)

type imageUpload struct {
	dirName       string
	options       GenerateOptions
	width, height int
	body          io.ReadSeeker
	contentType   string
}

func (s *Storage) writeImage(ctx context.Context, upload imageUpload) (int, error) {
	dir := s.dir(upload.dirName)
	if dir == nil {
		return 0, fmt.Errorf(storageNameErrorFormat, errDirNotFound, upload.dirName)
	}

	size, err := upload.body.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, fmt.Errorf("measure image: %w", err)
	}

	if _, err := upload.body.Seek(0, io.SeekStart); err != nil {
		return 0, fmt.Errorf("rewind image: %w", err)
	}

	var id int

	for attempt := range maxInsertAttempts {
		upload.options.Index = indexByAttempt(attempt)

		id, err = s.tryWriteImage(ctx, dir, upload, size)
		if err == nil {
			return id, nil
		}

		if !isFilenameCollision(err) {
			return 0, err
		}
	}

	return 0, fmt.Errorf("exhausted image filename attempts: %w", err)
}

func (s *Storage) tryWriteImage(ctx context.Context, dir *Dir, upload imageUpload, size int64) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin image write: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	count, err := imageDirectoryCount(ctx, tx, upload.dirName)
	if err != nil {
		return 0, err
	}

	// Generate the path using the next count. The unique filename constraint reserves it
	// without locking the shared directory counter during the upload.
	upload.options.Count = count + 1

	path := dir.NamingStrategy().Generate(upload.options)
	if err := lockImagePath(ctx, tx, upload.dirName, path); err != nil {
		return 0, err
	}

	var id int

	found, err := tx.Insert(schema.ImageTable).Rows(goqu.Record{
		schema.ImageTableWidthColName:      upload.width,
		schema.ImageTableHeightColName:     upload.height,
		schema.ImageTableDirColName:        upload.dirName,
		schema.ImageTableFilesizeColName:   size,
		schema.ImageTableFilepathColName:   path,
		schema.ImageTableDateAddColName:    schema.Now(),
		schema.ImageTableCropLeftColName:   0,
		schema.ImageTableCropTopColName:    0,
		schema.ImageTableCropWidthColName:  0,
		schema.ImageTableCropHeightColName: 0,
		schema.ImageTableS3ColName:         true,
	}).Returning(schema.ImageTableIDCol).Executor().ScanValContext(ctx, &id)
	if err != nil {
		return 0, fmt.Errorf("reserve image path: %w", err)
	}

	if !found {
		return 0, errNoRowsReturned
	}

	path, err = upload.attach(ctx, tx, dir, id, path)
	if err != nil {
		return 0, err
	}

	if err := s.putUpload(ctx, dir, upload, path, size); err != nil {
		return 0, err
	}

	if err := commitUpload(ctx, tx, upload.dirName); err != nil {
		// Commit may have succeeded despite a connection error. Release our
		// lock, then check ownership again before removing anything from S3.
		_ = tx.Rollback()

		return 0, errors.Join(err, s.discardUpload(ctx, dir, upload.dirName, path))
	}

	return id, nil
}

func imageDirectoryCount(ctx context.Context, tx *goqu.TxDatabase, dir string) (int, error) {
	var count int

	found, err := tx.Select(schema.ImageDirTableCountCol).From(schema.ImageDirTable).
		Where(schema.ImageDirTableDirCol.Eq(dir)).ScanValContext(ctx, &count)
	if err != nil {
		return 0, fmt.Errorf("read image directory count: %w", err)
	}

	if found {
		return count, nil
	}

	_, err = tx.Insert(schema.ImageDirTable).Rows(goqu.Record{
		schema.ImageDirTableDirColName: dir, schema.ImageDirTableCountColName: 0,
	}).OnConflict(goqu.DoNothing()).Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("create image directory: %w", err)
	}

	return 0, nil
}

func isFilenameCollision(err error) bool {
	pgErr, ok := errors.AsType[*pq.Error](err)

	return ok && util.IsPgDuplicateKeyError(err) && pgErr.Constraint == schema.ImageUniqueFilenameConstraint
}

// Writers and post-rename cleanup must agree on who owns a reusable object key.
func lockImagePath(ctx context.Context, tx *goqu.TxDatabase, dir, path string) error {
	key := goqu.Func("hashtextextended", "image/"+dir+"/"+path, 0)

	_, err := tx.Select(goqu.Func("pg_advisory_xact_lock", key)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("lock image path: %w", err)
	}

	return nil
}

func reserveFinalPath(ctx context.Context, tx *goqu.TxDatabase, id int, dir, path string) error {
	if err := lockImagePath(ctx, tx, dir, path); err != nil {
		return err
	}

	_, err := tx.Update(schema.ImageTable).Set(goqu.Record{schema.ImageTableFilepathColName: path}).
		Where(schema.ImageTableIDCol.Eq(id)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("reserve final image path: %w", err)
	}

	return nil
}

func (s *Storage) putUpload(ctx context.Context, dir *Dir, upload imageUpload, path string, size int64) error {
	// Owner callbacks may inspect the original (EXIF). Always rewind before writing it.
	if _, err := upload.body.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind image before upload: %w", err)
	}

	client, err := s.s3Client(ctx)
	if err != nil {
		return err
	}

	bucket := dir.Bucket()

	_, err = client.PutObject(ctx, &s3.PutObjectInput{
		Key:           &path,
		Body:          upload.body,
		StorageClass:  dir.storageClass,
		Bucket:        &bucket,
		ACL:           types.ObjectCannedACLPublicRead,
		ContentType:   &upload.contentType,
		ContentLength: &size,
	})
	if err != nil {
		return fmt.Errorf("upload image: PutObject: %w", err)
	}

	return nil
}

func commitUpload(ctx context.Context, tx *goqu.TxDatabase, dirName string) error {
	_, err := tx.Update(schema.ImageDirTable).Set(goqu.Record{
		schema.ImageDirTableCountColName: goqu.L("? + 1", schema.ImageDirTableCountCol),
	}).Where(schema.ImageDirTableDirCol.Eq(dirName)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("increment image directory count: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit image write: %w", err)
	}

	return nil
}

func (u imageUpload) attach(ctx context.Context, tx *goqu.TxDatabase, dir *Dir, id int, path string) (string, error) {
	if u.options.Attach == nil {
		return path, nil
	}

	pattern, err := u.options.Attach(ctx, tx, id)
	if err != nil {
		return "", fmt.Errorf("attach image: %w", err)
	}

	if pattern == "" {
		return path, nil
	}

	u.options.Pattern = pattern
	final := dir.NamingStrategy().Generate(u.options)

	return final, reserveFinalPath(ctx, tx, id, u.dirName, final)
}

func (s *Storage) discardUpload(ctx context.Context, dir *Dir, name, path string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), imageWriteTimeout)
	defer cancel()

	client, err := s.s3Client(cleanup)
	if err != nil {
		return err
	}

	return s.removeOldPath(cleanup, client, dir.Bucket(), schema.ImageRow{Dir: name, Filepath: path})
}
