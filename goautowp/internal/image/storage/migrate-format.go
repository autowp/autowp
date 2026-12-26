package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const s3ListPageSize = 1000

var (
	errFormatClassMissing  = errors.New("format storage class is not configured")
	errInvalidListedObject = errors.New("listed object has no key or ETag")
	errInvalidGrant        = errors.New("unsupported or incomplete object ACL")
)

type FormatMigrationOptions struct {
	Prefix, After string
	Limit         uint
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

		for _, obj := range page.Contents {
			if aws.ToString(obj.Key) == "" {
				return errInvalidListedObject
			}

			if string(obj.StorageClass) != string(dir.storageClass) {
				if err := migrateFormatObject(ctx, client, dir, obj, options.DryRun); err != nil {
					return fmt.Errorf("change class of %q (resume after %q): %w", *obj.Key, after, err)
				}

				candidates++
			}

			scanned++
			after = *obj.Key
		}

		if _, err := fmt.Fprintf(
			out,
			"scanned=%d candidates=%d dry_run=%t after=%q\n",
			scanned,
			candidates,
			options.DryRun,
			after,
		); err != nil {
			return fmt.Errorf("write migration progress: %w", err)
		}

		if !aws.ToBool(page.IsTruncated) || (options.Limit > 0 && scanned >= options.Limit) {
			return nil
		}

		if aws.ToString(page.NextContinuationToken) == "" ||
			aws.ToString(page.NextContinuationToken) == aws.ToString(list.ContinuationToken) {
			return errInventoryOrder
		}

		list.StartAfter = nil
		list.ContinuationToken = page.NextContinuationToken
	}
}

func migrateFormatObject(ctx context.Context, client *s3.Client, dir *Dir, obj types.Object, dryRun bool) error {
	if dryRun {
		return nil
	}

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
