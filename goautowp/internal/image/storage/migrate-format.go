package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"golang.org/x/sync/errgroup"
)

const (
	s3ListPageSize         = 1000
	formatProgressInterval = 10 * time.Second
	bytesPerMiB            = 1 << 20
)

var (
	errFormatClassMissing  = errors.New("format storage class is not configured")
	errInvalidListedObject = errors.New("listed object has no key or ETag")
	errInvalidGrant        = errors.New("unsupported or incomplete object ACL")
)

type FormatMigrationOptions struct {
	Prefix, After string
	Limit         uint
	Workers       int
	DryRun        bool
}

// MigrateFormatStorageClass processes one page at a time and prints a resumable cursor after each page.
func (s *Storage) MigrateFormatStorageClass(ctx context.Context, options FormatMigrationOptions, out io.Writer) error {
	dir := s.dir(s.formattedImageDirName)
	if dir == nil || dir.storageClass == "" {
		return errFormatClassMissing
	}

	client, err := s.s3Client(ctx)
	if err != nil {
		return err
	}

	if _, err := fmt.Fprintf(
		out,
		"starting bucket=%s workers=%d dry_run=%t\n",
		dir.bucket,
		max(1, options.Workers),
		options.DryRun,
	); err != nil {
		return fmt.Errorf("write migration progress: %w", err)
	}

	var progress formatMigrationProgress

	checkpoints := make(chan string)
	group, runCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		defer close(checkpoints)

		return migrateFormatPages(runCtx, client, dir, options, &progress, checkpoints)
	})
	group.Go(func() error {
		return progress.report(runCtx, out, checkpoints, formatProgressInterval)
	})

	return errutil.Wrap(group.Wait(), "run thumbnail migration")
}

type formatMigrationProgress struct {
	scanned, copied, bytes atomic.Uint64
}

func (p *formatMigrationProgress) report(
	ctx context.Context,
	out io.Writer,
	checkpoints <-chan string,
	interval time.Duration,
) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	previous := time.Now()

	var previousCopies uint64

	for {
		select {
		case <-ctx.Done():
			return nil
		case line, ok := <-checkpoints:
			if !ok {
				return nil
			}

			if _, err := fmt.Fprint(out, line); err != nil {
				return fmt.Errorf("write checkpoint: %w", err)
			}
		case now := <-ticker.C:
			copies := p.copied.Load()

			_, err := fmt.Fprintf(out, "scanned=%d copied=%d copied_MiB=%.2f objects/s=%.2f\n",
				p.scanned.Load(), copies, float64(p.bytes.Load())/bytesPerMiB,
				float64(copies-previousCopies)/now.Sub(previous).Seconds())
			if err != nil {
				return fmt.Errorf("write progress: %w", err)
			}

			previous, previousCopies = now, copies
		}
	}
}

func migrateFormatPages(
	ctx context.Context, client *s3.Client, dir *Dir, options FormatMigrationOptions,
	progress *formatMigrationProgress, checkpoints chan<- string,
) error {
	list := &s3.ListObjectsV2Input{Bucket: &dir.bucket, Prefix: aws.String(options.Prefix)}
	if options.After != "" {
		list.StartAfter = aws.String(options.After)
	}

	var scanned, candidates uint

	after := options.After

	for {
		if options.Limit > 0 {
			list.MaxKeys = aws.Int32(int32(min(options.Limit-scanned, s3ListPageSize)))
		}

		page, err := client.ListObjectsV2(ctx, list)
		if err != nil {
			return fmt.Errorf("list %s after %q: %w", dir.bucket, after, err)
		}

		progress.scanned.Add(uint64(len(page.Contents)))

		count, err := migrateFormatPage(ctx, client, dir, page.Contents, options, progress)
		if err != nil {
			return fmt.Errorf("migrate page (resume after %q): %w", after, err)
		}

		candidates += count
		scanned += uint(len(page.Contents))

		if len(page.Contents) > 0 {
			after = *page.Contents[len(page.Contents)-1].Key
		}

		select {
		case checkpoints <- fmt.Sprintf("scanned=%d candidates=%d dry_run=%t after=%q\n",
			scanned, candidates, options.DryRun, after):
		case <-ctx.Done():
			return errutil.Wrap(ctx.Err(), "publish checkpoint")
		}

		more, err := advanceFormatListing(list, page, scanned, options.Limit)
		if err != nil || !more {
			return err
		}
	}
}

// advanceFormatListing sets the cursor for the next page, if one is needed.
func advanceFormatListing(
	list *s3.ListObjectsV2Input,
	page *s3.ListObjectsV2Output,
	scanned, limit uint,
) (bool, error) {
	if !aws.ToBool(page.IsTruncated) || (limit > 0 && scanned >= limit) {
		return false, nil
	}

	next := aws.ToString(page.NextContinuationToken)
	if next == "" || next == aws.ToString(list.ContinuationToken) {
		return false, errInventoryOrder
	}

	list.StartAfter = nil
	list.ContinuationToken = page.NextContinuationToken

	return true, nil
}

func migrateFormatPage(
	ctx context.Context, client *s3.Client, dir *Dir, objects []types.Object, options FormatMigrationOptions,
	progress *formatMigrationProgress,
) (uint, error) {
	for _, obj := range objects {
		if aws.ToString(obj.Key) == "" {
			return 0, errInvalidListedObject
		}
	}

	group, workerCtx := errgroup.WithContext(ctx)
	group.SetLimit(max(1, min(options.Workers, len(objects))))

	var candidates uint

	for _, obj := range objects {
		if workerCtx.Err() != nil {
			break
		}

		if string(obj.StorageClass) == string(dir.storageClass) {
			continue
		}

		candidates++

		if options.DryRun {
			continue
		}

		group.Go(func() error {
			if err := migrateFormatObject(workerCtx, client, dir, obj); err != nil {
				return fmt.Errorf("change class of %q: %w", *obj.Key, err)
			}

			progress.bytes.Add(uint64(max(0, aws.ToInt64(obj.Size))))
			progress.copied.Add(1)

			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return 0, fmt.Errorf("migrate thumbnails: %w", err)
	}

	return candidates, errutil.Wrap(ctx.Err(), "scan thumbnails")
}

func migrateFormatObject(ctx context.Context, client *s3.Client, dir *Dir, obj types.Object) error {
	if aws.ToString(obj.ETag) == "" {
		return errInvalidListedObject
	}

	source := url.URL{Path: dir.bucket + "/" + *obj.Key}
	copyInput := &s3.CopyObjectInput{
		Bucket:            &dir.bucket,
		Key:               obj.Key,
		CopySource:        aws.String(strings.ReplaceAll(source.EscapedPath(), "+", "%2B")),
		CopySourceIfMatch: obj.ETag,
		StorageClass:      dir.storageClass,
		MetadataDirective: types.MetadataDirectiveCopy,
		TaggingDirective:  types.TaggingDirectiveCopy,
	}
	// CopyObject resets ACLs unless grants are supplied in the copy request itself.
	acl, err := client.GetObjectAcl(ctx, &s3.GetObjectAclInput{Bucket: &dir.bucket, Key: obj.Key})
	if err != nil {
		return fmt.Errorf("get object ACL: %w", err)
	}

	if err := setCopyGrants(copyInput, acl.Grants); err != nil {
		return err
	}

	if _, err := client.CopyObject(ctx, copyInput); err != nil {
		return fmt.Errorf("copy object in place: %w", err)
	}

	return nil
}

func setCopyGrants(input *s3.CopyObjectInput, grants []types.Grant) error {
	targets := map[types.Permission]**string{
		types.PermissionFullControl: &input.GrantFullControl,
		types.PermissionRead:        &input.GrantRead,
		types.PermissionReadAcp:     &input.GrantReadACP,
		types.PermissionWriteAcp:    &input.GrantWriteACP,
	}

	if len(grants) == 0 {
		return errInvalidGrant
	}

	for _, grant := range grants {
		target := targets[grant.Permission]

		grantee := grant.Grantee
		if target == nil || grantee == nil {
			return errInvalidGrant
		}

		var kind, id string

		switch grantee.Type {
		case types.TypeCanonicalUser:
			kind, id = "id", aws.ToString(grantee.ID)
		case types.TypeGroup:
			kind, id = "uri", aws.ToString(grantee.URI)
		case types.TypeAmazonCustomerByEmail:
			kind, id = "emailAddress", aws.ToString(grantee.EmailAddress)
		default:
			return errInvalidGrant
		}

		if id == "" || strings.ContainsAny(id, "\r\n") {
			return errInvalidGrant
		}

		value := kind + "=" + strconv.Quote(id)
		if *target != nil {
			value = **target + ", " + value
		}

		*target = aws.String(value)
	}

	return nil
}
