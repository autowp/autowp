package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/doug-martin/goqu/v9"
)

var errInventoryOrder = errors.New("S3 inventory is incomplete or not in byte order")

type inventory struct {
	Records          int64 `json:"records"`
	Objects          int64 `json:"objects"`
	Missing          int64 `json:"missing"`
	Untracked        int64 `json:"untracked"`
	Unreferenced     int64 `json:"unreferenced"`
	SizeMismatch     int64 `json:"size_mismatch"`
	Empty            int64 `json:"empty"`
	Quarantined      int64 `json:"quarantined"`
	MissingOriginal  int64 `json:"missing_original"`
	RetryableFormats int64 `json:"retryable_formats"`
}

type auditRow struct {
	size int64
	key  string
	used bool
}

// Audit merges two sorted streams. Only one S3 page and the current database row
// are retained. The listing must use the same byte order as PostgreSQL C.
func (s *Storage) Audit(ctx context.Context, name string, out io.Writer) error {
	dir := s.dir(name)
	if dir == nil {
		return fmt.Errorf(storageNameErrorFormat, errDirNotFound, name)
	}

	client, err := s.s3Client(ctx)
	if err != nil {
		return err
	}

	var report inventory
	if name == s.formattedImageDirName {
		if err := s.auditFormats(ctx, &report); err != nil {
			return err
		}
	}

	bucket := dir.Bucket()
	pages := s3.NewListObjectsV2Paginator(client, &s3.ListObjectsV2Input{Bucket: &bucket})

	rows, err := s.auditQuery(name).Executor().QueryContext(ctx)
	if err != nil {
		return fmt.Errorf("read image inventory: %w", err)
	}
	defer util.Close(rows)

	cursor := inventoryCursor{rows: rows, report: &report}
	if err := cursor.next(); err != nil {
		return err
	}

	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("list image inventory: %w", err)
		}

		for _, obj := range page.Contents {
			if err := cursor.compare(obj); err != nil {
				return err
			}
		}
	}

	for cursor.valid {
		report.Missing++

		if err := cursor.next(); err != nil {
			return err
		}
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf("finish image inventory: %w", err)
	}

	return errutil.Wrap(json.NewEncoder(out).Encode(report), "write inventory")
}

func (s *Storage) auditQuery(name string) *goqu.SelectDataset {
	// A format reservation does not establish ownership of its original.
	owners := s.db.Select(schema.PictureTableImageIDCol.As("owner_id")).From(schema.PictureTable).
		Union(s.db.Select(schema.UserTableImgCol).From(schema.UserTable)).
		Union(s.db.Select(schema.ItemTable.Col(schema.ItemTableLogoIDColName)).From(schema.ItemTable)).
		Union(s.db.Select(schema.ImageFormattedTableImageFormattedIDCol).From(schema.ImageFormattedTable))
	owner := goqu.I("owners.owner_id")

	return s.db.Select(schema.ImageTableFilepathCol, schema.ImageTableFilesizeCol, owner.IsNotNull()).
		From(schema.ImageTable).
		LeftJoin(owners.As("owners"), goqu.On(owner.Eq(schema.ImageTableIDCol))).
		Where(schema.ImageTableDirCol.Eq(name)).
		Order(goqu.L(`? COLLATE "C"`, schema.ImageTableFilepathCol).Asc())
}

func (s *Storage) auditFormats(ctx context.Context, report *inventory) error {
	var err error

	report.MissingOriginal, err = s.db.From(schema.ImageFormattedTable).
		LeftJoin(schema.ImageTable, goqu.On(schema.ImageFormattedTableImageIDCol.Eq(schema.ImageTableIDCol))).
		Where(schema.ImageTableIDCol.IsNull()).CountContext(ctx)
	if err != nil {
		return fmt.Errorf("count missing originals: %w", err)
	}

	report.RetryableFormats, err = s.db.From(schema.ImageFormattedTable).
		Where(schema.ImageFormattedTableImageFormattedIDCol.IsNull(),
			schema.ImageFormattedTableStatusCol.In(StatusFailed, StatusProcessing),
			goqu.Or(schema.ImageFormattedTableRetryAtCol.IsNull(), schema.ImageFormattedTableRetryAtCol.Lte(schema.Now())),
		).
		CountContext(ctx)

	return errutil.Wrap(err, "count retryable formats")
}

type inventoryCursor struct {
	rows     *sql.Rows
	report   *inventory
	row      auditRow
	valid    bool
	previous string
}

func (c *inventoryCursor) next() error {
	c.valid = c.rows.Next()
	if !c.valid {
		return errutil.Wrap(c.rows.Err(), "read image inventory")
	}

	row := &c.row
	if err := c.rows.Scan(&row.key, &row.size, &row.used); err != nil {
		return fmt.Errorf("scan image inventory: %w", err)
	}

	c.report.Records++
	if !row.used {
		c.report.Unreferenced++
	}

	return nil
}

func (c *inventoryCursor) compare(obj types.Object) error {
	if obj.Key == nil || obj.Size == nil || *obj.Key <= c.previous {
		return errInventoryOrder
	}

	key := *obj.Key
	c.previous = key

	c.report.Objects++
	for c.valid && c.row.key < key {
		c.report.Missing++
		if err := c.next(); err != nil {
			return err
		}
	}

	if !c.valid || c.row.key != key {
		if strings.HasPrefix(key, "lost-and-found/") || strings.HasPrefix(key, "lost-and-has-valid-copy/") {
			c.report.Quarantined++
		} else {
			c.report.Untracked++
		}

		return nil
	}

	if *obj.Size != c.row.size {
		c.report.SizeMismatch++
	}

	if *obj.Size == 0 {
		c.report.Empty++
	}

	return c.next()
}
