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
	"net/http"
	"time"

	"github.com/ajdnik/imghash/v2"
	"github.com/ajdnik/imghash/v2/hashtype"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/gen2brain/avif" // AVIF support
	_ "golang.org/x/image/bmp"    // BMP support
	_ "golang.org/x/image/webp"   // WEBP support
)

var (
	errImageResponse      = errors.New("unexpected image response")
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
	db       *goqu.Database
	rabbitMQ string
	config   config.DuplicateFinderConfig
}

func New(
	db *goqu.Database,
	rabbitMQ string,
	config config.DuplicateFinderConfig,
) (*Finder, error) {
	return &Finder{
		db:       db,
		rabbitMQ: rabbitMQ,
		config:   config,
	}, nil
}

// Index calculates and stores the picture hash and updates duplicate distances.
func (s *Finder) Index(ctx context.Context, id int64, url string) error {
	if id <= 0 {
		return errInvalidID
	}

	logging.Infof("Indexing picture %v", id)

	fetchCtx, cancel := context.WithTimeout(ctx, fetchImageTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("duplicatefinder.Index: NewRequestWithContext: %w", err)
	}

	resp, err := http.DefaultClient.Do(req) //nolint:bodyclose // Deferred util.Close handles the body.
	if err != nil {
		return fmt.Errorf("duplicatefinder.Index: Do: %w", err)
	}
	defer util.Close(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: HTTP %d", errImageResponse, resp.StatusCode)
	}

	hash, err := getFileHash(resp.Body)
	if err != nil {
		return err
	}

	return s.storeHash(ctx, id, bitString(hash))
}

func (s *Finder) HideSimilar(ctx context.Context, srcPictureID, dstPictureID int64) error {
	_, err := s.db.Update(schema.DfDistanceTable).
		Set(goqu.Record{
			schema.DfDistanceTableHideColName: true,
		}).
		Where(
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

	return errutil.Wrap(err, "duplicatefinder.HideSimilar: execute statement")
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

func (s *Finder) storeHash(ctx context.Context, id int64, hash string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin duplicate indexing: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Serialize index writers so two new pictures cannot both miss the other uncommitted hash.
	_, err = tx.Select(goqu.Func("pg_advisory_xact_lock", goqu.Func("hashtext", schema.DfHashTableName))).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("lock duplicate index: %w", err)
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
			goqu.Func("BIT_COUNT", goqu.L(
				"? # ?",
				own.Col(schema.DfHashTableHashColName),
				other.Col(schema.DfHashTableHashColName),
			)).As(distanceAlias),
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
