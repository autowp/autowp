package storage

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/doug-martin/goqu/v9"
)

func (s *Storage) renameImage(ctx context.Context, imageID int, options GenerateOptions) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin image rename: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var img schema.ImageRow

	found, err := tx.Select(schema.ImageTableDirCol, schema.ImageTableFilepathCol).
		From(schema.ImageTable).Where(schema.ImageTableIDCol.Eq(imageID)).
		ForUpdate(goqu.Wait).ScanStructContext(ctx, &img)
	if err != nil {
		return fmt.Errorf("lock image for rename: %w", err)
	}

	if !found {
		return ErrImageNotFound
	}

	if strings.ContainsAny(img.Filepath, "()") {
		return errParenthesisNotSupported
	}

	dir := s.dir(img.Dir)
	if dir == nil {
		return fmt.Errorf(storageNameErrorFormat, errDirNotFound, img.Dir)
	}

	options.Count, err = imageDirectoryCount(ctx, tx, img.Dir)
	if err != nil {
		return err
	}

	if options.Extension == "" {
		options.Extension = strings.TrimLeft(filepath.Ext(img.Filepath), ".")
	}

	if options.Extension == "" {
		options.Extension = defaultExtension
	}

	path := dir.NamingStrategy().Generate(options)
	if path == img.Filepath {
		return nil
	}

	if err := lockImagePath(ctx, tx, img.Dir, path); err != nil {
		return err
	}

	// Reserve the destination via the unique constraint, but keep the old URL visible until S3 succeeds.
	_, err = tx.Update(schema.ImageTable).
		Set(goqu.Record{schema.ImageTableFilepathColName: path}).
		Where(schema.ImageTableIDCol.Eq(imageID)).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("reserve rename destination: %w", err)
	}

	client, err := s.s3Client(ctx)
	if err != nil {
		return err
	}

	bucket := dir.Bucket()
	source := url.URL{Path: bucket + "/" + img.Filepath}

	_, err = client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:       &bucket,
		CopySource:   aws.String(source.EscapedPath()),
		StorageClass: dir.storageClass,
		Key:          &path,
		ACL:          types.ObjectCannedACLPublicRead,
	})
	if err != nil {
		return fmt.Errorf("rename image: CopyObject: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit image rename: %w", err)
	}

	// The new URL is live. Cleanup failures must not prevent indexing the published image.
	if err := s.removeOldPath(ctx, client, bucket, img); err != nil {
		logging.Warnf("clean up renamed image %s/%s: %v", bucket, img.Filepath, err)
	}

	return nil
}

func (s *Storage) removeOldPath(ctx context.Context, client *s3.Client, bucket string, img schema.ImageRow) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin old path cleanup: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := lockImagePath(ctx, tx, img.Dir, img.Filepath); err != nil {
		return err
	}

	var id int

	reused, err := tx.Select(schema.ImageTableIDCol).From(schema.ImageTable).
		Where(schema.ImageTableDirCol.Eq(img.Dir), schema.ImageTableFilepathCol.Eq(img.Filepath)).
		ScanValContext(ctx, &id)
	if err != nil {
		return fmt.Errorf("check old image path: %w", err)
	}

	if reused {
		return nil
	}

	_, err = client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &bucket, Key: &img.Filepath})

	return errutil.Wrap(err, "delete old image object")
}
