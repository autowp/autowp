package duplicatefinder

import (
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // GIF support
	_ "image/jpeg" // JPEG support
	_ "image/png"  // PNG support
	"io"
	"math/bits"
	"time"

	"github.com/ajdnik/imghash/v2"
	"github.com/ajdnik/imghash/v2/hashtype"
	"github.com/autowp/goautowp/internal/audit"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	_ "github.com/gen2brain/avif" // AVIF support
	_ "golang.org/x/image/bmp"    // BMP support
	_ "golang.org/x/image/webp"   // WEBP support
)

var (
	errSourceChanged      = errors.New("picture source changed during indexing")
	errInvalidID          = errors.New("invalid id provided")
	errUnexpectedHashType = errors.New("PDQ hasher: unexpected hash type")
)

// threshold is the maximum Hamming distance (out of 256 bits) for two PDQ
// hashes to be considered a likely duplicate. 31 is Meta's published
// recommendation for the PDQ algorithm.
const threshold = 31

// indexDelay is paced between processed AMQP messages so a large backlog
// (e.g. a full-catalogue reindex) doesn't hammer Postgres with back-to-back
// updateDistance scans over the whole df_hash table.
const indexDelay = 100 * time.Millisecond

// fetchImageTimeout bounds how long Index waits on the source image fetch
// (connection, headers, and body read/decode). ListenAMQP's consumer loop
// is single-threaded, so a hung remote host would otherwise stall the whole
// duplicate-finder queue indefinitely.
const fetchImageTimeout = 30 * time.Second

type Finder struct {
	readImage func(context.Context, int) (io.ReadCloser, error)
	db        *goqu.Database
	rabbitMQ  string
	config    config.DuplicateFinderConfig
}

func New(
	db *goqu.Database,
	rabbitMQ string,
	config config.DuplicateFinderConfig,
	readImage func(context.Context, int) (io.ReadCloser, error),
) (*Finder, error) {
	return &Finder{
		readImage: readImage,
		db:        db,
		rabbitMQ:  rabbitMQ,
		config:    config,
	}, nil
}

type source struct {
	ImageID int    `db:"image_id"`
	Version string `db:"version"`
}

// xmin detects edits even when an object is rewritten at the same path and size.
// It is only compared across one fetch, never persisted as a version number.
func sourceQuery(q *goqu.SelectDataset, id int64) *goqu.SelectDataset {
	return q.From(schema.PictureTable).
		Select(schema.PictureTableImageIDCol, goqu.Cast(schema.ImageTable.Col("xmin"), "text").As("version")).
		Join(schema.ImageTable, goqu.On(schema.ImageTableIDCol.Eq(schema.PictureTableImageIDCol))).
		Where(schema.PictureTableIDCol.Eq(id))
}

// Index reads the current original from storage. URLs in older queue messages
// can already have been reassigned to another picture.
func (s *Finder) Index(ctx context.Context, id int64) error {
	if id <= 0 {
		return errInvalidID
	}

	var src source

	found, err := sourceQuery(s.db.Select(), id).ScanStructContext(ctx, &src)
	if err != nil {
		return fmt.Errorf("resolve picture source: %w", err)
	}

	if !found {
		return nil
	}

	hash, err := s.readHash(ctx, src.ImageID)
	if err != nil {
		return err
	}

	return s.storeHash(ctx, id, hash, src)
}

func (s *Finder) HideSimilar(ctx context.Context, srcPictureID, dstPictureID, moderator int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin duplicate moderation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := lockIndex(ctx, tx); err != nil {
		return err
	}

	res, err := tx.Update(schema.DfDistanceTable).
		Set(goqu.Record{
			schema.DfDistanceTableHideColName: true,
		}).
		Where(schema.DfDistanceTableHideCol.IsFalse(),
			goqu.Or(
				goqu.And(
					schema.DfDistanceTableSrcPictureIDCol.Eq(srcPictureID),
					schema.DfDistanceTableDstPictureIDCol.Eq(dstPictureID),
				),
				goqu.And(
					schema.DfDistanceTableSrcPictureIDCol.Eq(dstPictureID),
					schema.DfDistanceTableDstPictureIDCol.Eq(srcPictureID),
				),
			),
		).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("hide duplicates: %w", err)
	}

	count, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count hidden matches: %w", err)
	}

	if count == 0 {
		return nil
	}

	if err := audit.AddTx(
		ctx,
		tx,
		audit.Event{
			UserID:   moderator,
			Message:  "Отменено предупреждение о повторе",
			Pictures: []int64{srcPictureID, dstPictureID},
		},
	); err != nil {
		return fmt.Errorf("audit duplicate moderation: %w", err)
	}

	return errutil.Wrap(tx.Commit(), "commit duplicate moderation")
}

// getFileHash computes a 256-bit PDQ perceptual hash of the image.
// PDQ (Meta's "Perceptual DCT Quality" hash) is far more resistant to
// rescaling, recompression, and minor edits than a plain 64-bit pHash,
// which makes it a better fit for catalogue duplicate detection.
func getFileHash(reader io.Reader) ([]byte, error) {
	img, _, err := image.Decode(reader)
	if err != nil {
		return nil, fmt.Errorf("duplicatefinder.getFileHash: Decode: %w", err)
	}

	hasher, err := imghash.NewPDQ()
	if err != nil {
		return nil, fmt.Errorf("duplicatefinder.getFileHash: NewPDQ: %w", err)
	}

	hash, err := hasher.Calculate(img)
	if err != nil {
		return nil, fmt.Errorf("duplicatefinder.getFileHash: Calculate: %w", err)
	}

	bin, ok := hash.(hashtype.Binary)
	if !ok {
		return nil, errUnexpectedHashType
	}

	return []byte(bin), nil
}

// hammingDistance returns the number of differing bits between two
// equal-length PDQ hashes. Mirrors, in Go, the distance the SQL in
// updateDistance computes via bit_count(a.hash # b.hash) — kept as a pure
// function so hash quality can be unit tested without a database.
func hammingDistance(a, b []byte) int {
	distance := 0
	for i := range a {
		distance += bits.OnesCount8(a[i] ^ b[i])
	}

	return distance
}

// bitString renders a 32-byte PDQ hash as Postgres bit-string text (256
// '0'/'1' characters) for storage in the df_hash.hash bit(256) column.
// Postgres has no cast from bytea to bit/bit varying, so the hash can't be
// passed through as a []byte parameter.
func bitString(hash []byte) string {
	out := make([]byte, 0, len(hash)*8) //nolint:mnd // Each hash byte expands to eight bits.
	for _, b := range hash {
		for i := 7; i >= 0; i-- {
			bit := byte('0')
			if b&(1<<uint(i)) != 0 {
				bit = '1'
			}

			out = append(out, bit)
		}
	}

	return string(out)
}

func (s *Finder) storeHash(ctx context.Context, id int64, hash string, src source) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin duplicate indexing: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var current source

	found, err := sourceQuery(tx.Select(), id).ForShare(goqu.Wait).ScanStructContext(ctx, &current)
	if err != nil {
		return fmt.Errorf("verify picture source: %w", err)
	}

	if !found {
		return nil
	}

	if current != src {
		return errSourceChanged
	}

	if err := lockIndex(ctx, tx); err != nil {
		return err
	}

	_, err = tx.Insert(schema.DfHashTable).Rows(goqu.Record{
		schema.DfHashTablePictureIDColName: id,
		schema.DfHashTableHashColName:      hash,
	}).OnConflict(goqu.DoUpdate(schema.DfHashTablePictureIDColName, goqu.Record{
		schema.DfHashTableHashColName: schema.Excluded(schema.DfHashTableHashColName),
	})).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("store picture hash: %w", err)
	}

	if err := updateDistance(ctx, tx, id); err != nil {
		return err
	}

	return errutil.Wrap(tx.Commit(), "commit duplicate index")
}

// Serialize hash writers and moderator decisions across the delete/insert rebuild.
func lockIndex(ctx context.Context, tx *goqu.TxDatabase) error {
	_, err := tx.Select(goqu.Func("pg_advisory_xact_lock", goqu.Func("hashtext", schema.DfHashTableName))).
		Executor().
		ExecContext(ctx)

	return errutil.Wrap(err, "lock duplicate index")
}

func updateDistance(ctx context.Context, tx *goqu.TxDatabase, id int64) error {
	const (
		ownAlias      = "own"
		otherAlias    = "other"
		distanceAlias = "distance"
	)

	own := goqu.T(ownAlias)
	other := goqu.T(otherAlias)

	var sts []struct {
		PictureID int64 `db:"picture_id"`
		Distance  int   `db:"distance"`
	}

	err := tx.Select(goqu.Star()).
		From(tx.Select(
			other.Col(schema.DfHashTablePictureIDColName),
			hashDistance(
				own.Col(schema.DfHashTableHashColName),
				other.Col(schema.DfHashTableHashColName),
			).As(distanceAlias),
		).
			From(
				schema.DfHashTable.As(ownAlias),
				schema.DfHashTable.As(otherAlias),
			).
			Where(
				own.Col(schema.DfHashTablePictureIDColName).Eq(id),
				other.Col(schema.DfHashTablePictureIDColName).Neq(id),
			)).
		Where(goqu.C(distanceAlias).Lte(threshold)).Executor().ScanStructsContext(ctx, &sts)
	if err != nil {
		return fmt.Errorf("duplicatefinder.updateDistance: scan rows: %w", err)
	}

	// Rebuild visible matches but keep moderator decisions across retries and reindexing.
	_, err = tx.Delete(schema.DfDistanceTable).Where(
		schema.DfDistanceTableHideCol.IsFalse(),
		goqu.Or(schema.DfDistanceTableSrcPictureIDCol.Eq(id), schema.DfDistanceTableDstPictureIDCol.Eq(id)),
	).Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("clear old duplicate matches: %w", err)
	}

	if len(sts) == 0 {
		return nil
	}

	records := make([]goqu.Record, 0, len(sts)*2)

	for _, st := range sts {
		records = append(records, goqu.Record{
			schema.DfDistanceTableSrcPictureIDColName: id,
			schema.DfDistanceTableDstPictureIDColName: st.PictureID,
			schema.DfDistanceTableDistanceColName:     st.Distance,
			schema.DfDistanceTableHideColName:         false,
		}, goqu.Record{
			schema.DfDistanceTableSrcPictureIDColName: st.PictureID,
			schema.DfDistanceTableDstPictureIDColName: id,
			schema.DfDistanceTableDistanceColName:     st.Distance,
			schema.DfDistanceTableHideColName:         false,
		})
	}

	_, err = tx.Insert(schema.DfDistanceTable).
		Rows(records).
		OnConflict(goqu.DoUpdate(
			schema.DfDistanceTableSrcPictureIDColName+","+schema.DfDistanceTableDstPictureIDColName,
			goqu.Record{
				schema.DfDistanceTableDistanceColName: schema.Excluded(schema.DfDistanceTableDistanceColName),
			},
		)).
		Executor().ExecContext(ctx)

	return errutil.Wrap(err, "duplicatefinder.updateDistance: execute statement")
}

func (s *Finder) readHash(ctx context.Context, imageID int) (string, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, fetchImageTimeout)
	defer cancel()

	body, err := s.readImage(fetchCtx, imageID)
	if err != nil {
		return "", fmt.Errorf("read original image: %w", err)
	}
	defer util.Close(body)

	hash, err := getFileHash(body)
	if err != nil {
		return "", err
	}

	return bitString(hash), nil
}

func hashDistance(left, right exp.IdentifierExpression) exp.SQLFunctionExpression {
	return goqu.Func("bit_count", goqu.L("? # ?", left, right))
}
