package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // GIF support
	_ "image/jpeg" // JPEG support
	_ "image/png"  // PNG support
	"io"
	"math"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/image/sampler"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/doug-martin/goqu/v9"
	_ "github.com/gen2brain/avif" // AVIF support
	_ "golang.org/x/image/bmp"    // BMP support
	_ "golang.org/x/image/webp"   // WEBP support
	"gopkg.in/gographics/imagick.v3/imagick"
)

const storageNameErrorFormat = "%w: `%s`"

const (
	StatusDefault    int = 0
	StatusProcessing int = 1
	StatusFailed     int = 2
)

const (
	maxInsertAttempts         = 15
	imageWriteTimeout         = 2 * time.Minute
	formatFailureTimeout      = 5 * time.Second
	maxSameSizeObjectsToFetch = 10
	defaultExtension          = sampler.JPEGExtension
	listBrokenImagesPerPage   = 1000
)

var (
	// ErrImageNotFound is returned by every Storage method that looks a row up by image id
	// (Image, ImageBlob, FormattedImage, RemoveImage, ChangeImageName, ...) when that row is
	// absent. Callers should test for it with errors.Is rather than for sql.ErrNoRows, which is
	// kept as an internal detail of the package.
	ErrImageNotFound           = errors.New("image not found")
	errDirNotFound             = errors.New("dir not defined")
	errFormatNotFound          = errors.New("format not found")
	errFailedToFormatImage     = errors.New("failed to format image")
	errFailedToGetImageSize    = errors.New("failed to get image size")
	errInvalidImageID          = errors.New("invalid image id provided")
	errFileSizeDetectionFailed = errors.New("failed to determine file size")
	errParenthesisNotSupported = errors.New("change image name for keys with parenthesis is not supported")
	errNoRowsReturned          = errors.New("no rows returned")
)

type Storage struct {
	config                config.ImageStorageConfig
	db                    *goqu.Database
	dirs                  map[string]*Dir
	formats               map[string]*sampler.Format
	formattedImageDirName string
	sampler               *sampler.Sampler

	// Built once, on first use, and shared from then on - see s3Client.
	s3ClientMutex sync.Mutex
	s3ClientValue *s3.Client
}

type FlushOptions struct {
	Image    int
	Format   string
	Ext      string
	Recreate bool
	Limit    uint
}

func NewStorage(db *goqu.Database, config config.ImageStorageConfig) (*Storage, error) {
	dirs := make(map[string]*Dir)

	for dirName, dirConfig := range config.Dirs {
		dir, err := NewDir(dirConfig.Bucket, dirConfig.NamingStrategy)
		if err != nil {
			return nil, err
		}

		dirs[dirName] = dir
	}

	formats := make(map[string]*sampler.Format)
	for formatName, formatConfig := range config.Formats {
		formats[formatName] = sampler.NewFormat(formatConfig)
	}

	return &Storage{
		config:                config,
		db:                    db,
		dirs:                  dirs,
		formats:               formats,
		formattedImageDirName: "format",
		sampler:               sampler.NewSampler(),
	}, nil
}

func (s *Storage) Image(ctx context.Context, id int) (*Image, error) {
	imgs, err := s.Images(ctx, []int{id})
	if err != nil {
		return nil, err
	}

	if len(imgs) == 0 {
		return nil, ErrImageNotFound
	}

	return imgs[id], nil
}

func (s *Storage) Images(ctx context.Context, ids []int) (map[int]*Image, error) {
	var (
		sts    []schema.ImageRow
		result = make(map[int]*Image, len(ids))
	)

	if len(ids) == 0 {
		return result, nil
	}

	err := s.db.Select(
		schema.ImageTableIDCol,
		schema.ImageTableWidthCol,
		schema.ImageTableHeightCol,
		schema.ImageTableFilesizeCol,
		schema.ImageTableFilepathCol,
		schema.ImageTableDirCol,
		schema.ImageTableCropLeftCol,
		schema.ImageTableCropTopCol,
		schema.ImageTableCropWidthCol,
		schema.ImageTableCropHeightCol,
	).
		From(schema.ImageTable).
		Where(schema.ImageTableIDCol.In(ids)).
		ScanStructsContext(ctx, &sts)
	if err != nil {
		return nil, fmt.Errorf("storage.Images: scan rows: %w", err)
	}

	for _, st := range sts {
		img := Image{
			id:         st.ID,
			width:      st.Width,
			height:     st.Height,
			filepath:   st.Filepath,
			filesize:   st.Filesize,
			dir:        st.Dir,
			cropLeft:   st.CropLeft,
			cropTop:    st.CropTop,
			cropWidth:  st.CropWidth,
			cropHeight: st.CropHeight,
		}

		err = s.populateSrc(ctx, &img)
		if err != nil {
			return nil, err
		}

		result[int(st.ID)] = &img
	}

	return result, nil
}

func (s *Storage) FormattedImage(ctx context.Context, id int, formatName string) (*Image, error) {
	var row schema.ImageRow

	success, err := s.db.Select(
		schema.ImageTableIDCol, schema.ImageTableWidthCol, schema.ImageTableHeightCol, schema.ImageTableFilesizeCol,
		schema.ImageTableFilepathCol, schema.ImageTableDirCol,
	).
		From(schema.ImageTable).
		Join(
			schema.ImageFormattedTable,
			goqu.On(schema.ImageTableIDCol.Eq(schema.ImageFormattedTableImageFormattedIDCol)),
		).
		Where(
			schema.ImageFormattedTableImageIDCol.Eq(id),
			schema.ImageFormattedTableFormatCol.Eq(formatName),
		).ScanStructContext(ctx, &row)
	if err != nil {
		return nil, fmt.Errorf("storage.FormattedImage: scan result: %w", err)
	}

	if success {
		var img Image

		img.id = row.ID
		img.width = row.Width
		img.height = row.Height
		img.filesize = row.Filesize
		img.filepath = row.Filepath
		img.dir = row.Dir

		err = s.populateSrc(ctx, &img)
		if err != nil {
			return nil, err
		}

		return &img, nil
	}

	formattedImageID, err := s.doFormatImage(ctx, id, formatName)
	if err != nil {
		return nil, fmt.Errorf("doFormatImage(): %w", err)
	}

	return s.Image(ctx, formattedImageID)
}

func (s *Storage) ImageBlob(ctx context.Context, imageID int) (io.ReadCloser, error) {
	// find source image
	var iRow schema.ImageRow

	success, err := s.db.Select(
		schema.ImageTableIDCol,
		schema.ImageTableFilepathCol,
		schema.ImageTableDirCol,
	).
		From(schema.ImageTable).
		Where(schema.ImageTableIDCol.Eq(imageID)).
		ScanStructContext(ctx, &iRow)
	if err != nil {
		return nil, fmt.Errorf("storage.ImageBlob: scan result: %w", err)
	}

	if !success {
		return nil, ErrImageNotFound
	}

	dir := s.dir(iRow.Dir)
	if dir == nil {
		return nil, fmt.Errorf(storageNameErrorFormat, errDirNotFound, iRow.Dir)
	}

	bucket := dir.Bucket()

	s3Client, err := s.s3Client(ctx)
	if err != nil {
		return nil, err
	}

	object, err := s3Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &bucket,
		Key:    &iRow.Filepath,
	})
	if err != nil {
		return nil, fmt.Errorf("s3Client.GetObject(%s, %s): %w", bucket, iRow.Filepath, err)
	}

	return object.Body, nil
}

func (s *Storage) Format(name string) *sampler.Format {
	format, ok := s.formats[name]
	if ok {
		return format
	}

	return nil
}

func (s *Storage) AddImageFromImagick(
	ctx context.Context,
	mw *imagick.MagickWand,
	dirName string,
	options GenerateOptions,
) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, fmt.Errorf("before image write: %w", err)
	}

	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), imageWriteTimeout)
	defer cancel()

	return s.addImageFromImagick(writeCtx, mw, dirName, options)
}

func (s *Storage) RemoveImage(ctx context.Context, imageID int) error {
	var row schema.ImageRow

	success, err := s.db.Select(schema.ImageTableIDCol, schema.ImageTableDirCol, schema.ImageTableFilepathCol).
		From(schema.ImageTable).
		Where(schema.ImageTableIDCol.Eq(imageID)).
		ScanStructContext(ctx, &row)
	if err != nil {
		return fmt.Errorf("storage.RemoveImage: scan result: %w", err)
	}

	if !success {
		return ErrImageNotFound
	}

	logging.Infof("removing image `%s/%s`", row.Dir, row.Filepath)

	ctx = context.WithoutCancel(ctx)

	err = s.Flush(ctx, FlushOptions{
		Image: int(row.ID),
	})
	if err != nil {
		return err
	}

	// to save remove formatted image
	_, err = s.db.Delete(schema.ImageFormattedTable).
		Where(schema.ImageFormattedTableImageFormattedIDCol.Eq(row.ID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("storage.RemoveImage: execute statement: %w", err)
	}

	// important to delete row first
	_, err = s.db.Delete(schema.ImageTable).
		Where(schema.ImageTableIDCol.Eq(row.ID)).
		Executor().
		ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("storage.RemoveImage: execute statement: %w", err)
	}

	dir := s.dir(row.Dir)
	if dir == nil {
		return fmt.Errorf(storageNameErrorFormat, errDirNotFound, row.Dir)
	}

	s3Client, err := s.s3Client(ctx)
	if err != nil {
		return err
	}

	bucket := dir.Bucket()
	key := row.Filepath

	_, err = s3Client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: &bucket,
		Key:    &key,
	})
	if err != nil {
		return fmt.Errorf("storage.RemoveImage: DeleteObject: %w", err)
	}

	return nil
}

func (s *Storage) Flush(ctx context.Context, options FlushOptions) error {
	sqSelect := s.formattedImagesQuery(options)

	var rows []schema.ImageFormattedRow

	err := sqSelect.ScanStructsContext(ctx, &rows)
	if err != nil {
		return fmt.Errorf("storage.Flush: scan rows: %w", err)
	}

	ctx = context.WithoutCancel(ctx)

	for _, row := range rows {
		logging.Infof("flushing image `%d/%s`", row.ImageID, row.Format)

		if row.ImageFormattedID.Valid && row.ImageFormattedID.Int32 > 0 {
			err = s.RemoveImage(ctx, int(row.ImageFormattedID.Int32))
			if err != nil {
				return err
			}
		}

		_, err = s.db.Delete(schema.ImageFormattedTable).
			Where(
				schema.ImageFormattedTableImageIDCol.Eq(row.ImageID),
				schema.ImageFormattedTableFormatCol.Eq(row.Format),
			).
			Executor().ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("storage.Flush: execute statement: %w", err)
		}

		if options.Recreate {
			_, err = s.FormattedImage(ctx, row.ImageID, row.Format)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *Storage) ChangeImageName(ctx context.Context, imageID int, options GenerateOptions) error {
	var img schema.ImageRow

	success, err := s.db.Select(schema.ImageTableIDCol, schema.ImageTableDirCol, schema.ImageTableFilepathCol).
		From(schema.ImageTable).
		Where(schema.ImageTableIDCol.Eq(imageID)).
		ScanStructContext(ctx, &img)
	if err != nil {
		return fmt.Errorf("storage.ChangeImageName: scan result: %w", err)
	}

	if !success {
		return ErrImageNotFound
	}

	if strings.Contains(img.Filepath, "(") || strings.Contains(img.Filepath, ")") {
		return errParenthesisNotSupported
	}

	dir := s.dir(img.Dir)
	if dir == nil {
		return fmt.Errorf(storageNameErrorFormat, errDirNotFound, img.Dir)
	}

	if len(options.Extension) == 0 {
		options.Extension = strings.TrimLeft(filepath.Ext(img.Filepath), ".")
	}

	var insertAttemptException error

	s3Client, err := s.s3Client(ctx)
	if err != nil {
		return err
	}

	sourceURL := url.URL{Path: dir.Bucket() + "/" + img.Filepath}
	bucket := dir.Bucket()

	ctx = context.WithoutCancel(ctx)

	for attemptIndex := range maxInsertAttempts {
		options.Index = indexByAttempt(attemptIndex)

		destFileName, err := s.createImagePath(ctx, img.Dir, options)
		if err != nil {
			return err
		}

		if destFileName == img.Filepath {
			// The image already sits at a name that satisfies the pattern - nothing to
			// rename. Treat it as success: a concurrent correction (e.g. triggered by an
			// item rename) may have already moved the file before this call ran, and with
			// the copy&delete implementation a self-rename would copy the object onto
			// itself and then delete it.
			return nil
		}

		destURL := url.URL{Path: destFileName}
		escapedDestURL := destURL.EscapedPath()

		_, insertAttemptException = s.db.Update(schema.ImageTable).
			Set(goqu.Record{schema.ImageTableFilepathColName: destFileName}).
			Where(schema.ImageTableIDCol.Eq(img.ID)).
			Executor().ExecContext(ctx)
		if insertAttemptException == nil {
			_, err = s3Client.CopyObject(ctx, &s3.CopyObjectInput{
				Bucket:     &bucket,
				CopySource: aws.String(sourceURL.EscapedPath()),
				Key:        aws.String(escapedDestURL),
				ACL:        types.ObjectCannedACLPublicRead,
			})
			if err != nil {
				logging.Errorf(
					"CopyObject from `%s` to `%s` failed: %s",
					sourceURL.EscapedPath(),
					escapedDestURL,
					err.Error(),
				)

				return fmt.Errorf("storage.ChangeImageName: CopyObject: %w", err)
			}

			fpath := img.Filepath

			_, err = s3Client.DeleteObject(ctx, &s3.DeleteObjectInput{
				Bucket: &bucket,
				Key:    &fpath,
			})
			if err != nil {
				return fmt.Errorf("storage.ChangeImageName: DeleteObject: %w", err)
			}

			break
		}
	}

	return errutil.Wrap(insertAttemptException, "storage.ChangeImageName: execute statement")
}

func (s *Storage) AddImageFromFilepath(
	ctx context.Context,
	rootDir, file, dirName string,
	options GenerateOptions,
) (int, error) {
	handle, err := os.OpenInRoot(rootDir, file)
	if err != nil {
		return 0, fmt.Errorf("storage.AddImageFromFilepath: OpenInRoot: %w", err)
	}
	defer util.Close(handle)

	return s.AddImageFromReader(ctx, handle, dirName, options)
}

func (s *Storage) AddImageFromReader(
	ctx context.Context,
	handle io.ReadSeeker,
	dirName string,
	options GenerateOptions,
) (int, error) {
	imageInfo, imageType, err := image.DecodeConfig(handle)
	if err != nil {
		return 0, fmt.Errorf("storage.AddImageFromReader: DecodeConfig: %w", err)
	}

	if imageInfo.Width <= 0 || imageInfo.Height <= 0 {
		return 0, fmt.Errorf(
			"%w: (%v x %v)",
			errFailedToGetImageSize,
			imageInfo.Width,
			imageInfo.Height,
		)
	}

	if len(options.Extension) == 0 {
		options.Extension, err = sampler.GoFormat2Extension(imageType)
		if err != nil {
			return 0, fmt.Errorf("storage.AddImageFromReader: GoFormat2Extension: %w", err)
		}
	}

	dir := s.dir(dirName)
	if dir == nil {
		return 0, fmt.Errorf(storageNameErrorFormat, errDirNotFound, dirName)
	}

	ctx = context.WithoutCancel(ctx)

	var filesize int64

	id, err := s.generateLockWrite(
		ctx,
		dirName,
		options,
		imageInfo.Width,
		imageInfo.Height,
		func(fileName string) error {
			bucket := dir.Bucket()

			contentType, err := sampler.ExtensionContentType(options.Extension)
			if err != nil {
				return fmt.Errorf("storage.AddImageFromReader: ExtensionContentType: %w", err)
			}

			_, err = handle.Seek(0, 0)
			if err != nil {
				return fmt.Errorf("storage.AddImageFromReader: Seek: %w", err)
			}

			s3Client, err := s.s3Client(ctx)
			if err != nil {
				return err
			}

			_, err = s3Client.PutObject(ctx, &s3.PutObjectInput{
				Key:         &fileName,
				Body:        handle,
				Bucket:      &bucket,
				ACL:         types.ObjectCannedACLPublicRead,
				ContentType: &contentType,
			})
			if err != nil {
				return fmt.Errorf("storage.AddImageFromReader: PutObject: %w", err)
			}

			res, err := s3Client.HeadObject(ctx, &s3.HeadObjectInput{
				Key:    &fileName,
				Bucket: &bucket,
			})
			if err != nil {
				return fmt.Errorf("storage.AddImageFromReader: HeadObject: %w", err)
			}

			if res.ContentLength == nil {
				return errFileSizeDetectionFailed
			}

			filesize = *res.ContentLength

			return nil
		},
	)
	if err != nil {
		return 0, err
	}

	/*$exif = $this->extractEXIF($id);
	  if ($exif) {
	  	$exif = json_encode($exif, JSON_INVALID_UTF8_SUBSTITUTE | JSON_THROW_ON_ERROR);
	  }*/

	_, err = s.db.Update(schema.ImageTable).
		Set(goqu.Record{schema.ImageTableFilesizeColName: filesize}).
		Where(schema.ImageTableIDCol.Eq(id)).
		Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("storage.AddImageFromReader: execute statement: %w", err)
	}

	return id, nil
}

func (s *Storage) AddImageFromBlob(
	ctx context.Context,
	blob []byte,
	dirName string,
	options GenerateOptions,
) (int, error) {
	mw := imagick.NewMagickWand()
	defer mw.Destroy()

	if err := mw.ReadImageBlob(blob); err != nil {
		return 0, fmt.Errorf("storage.AddImageFromBlob: ReadImageBlob: %w", err)
	}

	id, err := s.AddImageFromImagick(ctx, mw, dirName, options)
	if err != nil {
		return 0, err
	}

	return id, nil
}

func (s *Storage) Flop(ctx context.Context, imageID int) error {
	return s.doImagickOperation(ctx, imageID, func(mw *imagick.MagickWand) (bool, error) {
		return true, mw.FlopImage()
	})
}

func (s *Storage) Normalize(ctx context.Context, imageID int) error {
	return s.doImagickOperation(ctx, imageID, func(mw *imagick.MagickWand) (bool, error) {
		return true, mw.NormalizeImage()
	})
}

// StripEXIFIfContains checks every embedded metadata property of the stored original image
// (EXIF, IPTC, XMP - a photographer's name commonly lives in any of these, not just the EXIF
// Artist/Copyright tags read by pictures.processEXIF, so all of them are searched) for any of
// needles as a case-insensitive substring - callers should pass every localized spelling of the
// name, not just one - and only if one is found strips every metadata property and rewrites the
// object. Same operation the `strip: true` format option applies to generated variants (see
// image/sampler/sampler.go), but here rewriting the archived original itself rather than a
// derived copy. Leaves the image untouched (no write) when nothing matches, so unrelated metadata
// (camera model, other legitimate credits) on pictures that merely lost this one author's
// catalogue link is not destroyed needlessly. Reports whether anything was stripped.
func (s *Storage) StripEXIFIfContains(ctx context.Context, imageID int, needles []string) (bool, error) {
	lowered := make([]string, 0, len(needles))

	for _, needle := range needles {
		needle = strings.ToLower(strings.TrimSpace(needle))
		if needle != "" {
			lowered = append(lowered, needle)
		}
	}

	if len(lowered) == 0 {
		return false, nil
	}

	matched := false

	err := s.doImagickOperation(ctx, imageID, func(mw *imagick.MagickWand) (bool, error) {
		matched = hasMatchingProperty(mw, lowered)

		if !matched {
			return false, nil
		}

		return true, mw.StripImage()
	})

	return matched, err
}

func hasMatchingProperty(mw *imagick.MagickWand, needles []string) bool {
	for _, name := range mw.GetImageProperties("*") {
		value := strings.ToLower(mw.GetImageProperty(name))
		for _, needle := range needles {
			if strings.Contains(value, needle) {
				return true
			}
		}
	}

	return false
}

func (s *Storage) SetImageCrop(ctx context.Context, imageID int, crop sampler.Crop) error {
	if imageID <= 0 {
		return fmt.Errorf("%w: `%v`", errInvalidImageID, imageID)
	}

	if crop.Left < 0 || crop.Top < 0 || crop.Width <= 0 || crop.Height <= 0 {
		crop.Left = 0
		crop.Top = 0
		crop.Width = 0
		crop.Height = 0
	} else {
		img, err := s.Image(ctx, imageID)
		if err != nil {
			return err
		}

		crop = sampler.Crop(util.IntersectBounds(util.Rect[int](crop), util.Rect[int]{
			Left:   0,
			Top:    0,
			Width:  int(img.Width()),
			Height: int(img.Height()),
		}))

		isFull := crop.Left == 0 && crop.Top == 0 && crop.Width == int(img.Width()) && crop.Height == int(img.Height())
		if isFull {
			crop.Left = 0
			crop.Top = 0
			crop.Width = 0
			crop.Height = 0
		}
	}

	ctx = context.WithoutCancel(ctx)

	_, err := s.db.Update(schema.ImageTable).
		Set(goqu.Record{
			schema.ImageTableCropLeftColName:   crop.Left,
			schema.ImageTableCropTopColName:    crop.Top,
			schema.ImageTableCropWidthColName:  crop.Width,
			schema.ImageTableCropHeightColName: crop.Height,
		}).
		Where(schema.ImageTableIDCol.Eq(imageID)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("storage.SetImageCrop: execute statement: %w", err)
	}

	for formatName, format := range s.formats {
		if !format.IsIgnoreCrop() {
			err = s.Flush(ctx, FlushOptions{
				Format: formatName,
				Image:  imageID,
			})
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *Storage) ImageCrop(ctx context.Context, imageID int) (*sampler.Crop, error) {
	var crop sampler.Crop

	success, err := s.db.Select(
		schema.ImageTableCropLeftCol,
		schema.ImageTableCropTopCol,
		schema.ImageTableCropWidthCol,
		schema.ImageTableCropHeightCol,
	).
		From(schema.ImageTable).
		Where(
			schema.ImageTableIDCol.Eq(imageID),
			schema.ImageTableCropWidthCol.Gt(0),
			schema.ImageTableCropHeightCol.Gt(0),
		).ScanStructContext(ctx, &crop)
	if err != nil {
		return nil, fmt.Errorf("storage.ImageCrop: scan result: %w", err)
	}

	if !success {
		return nil, sql.ErrNoRows
	}

	return &crop, nil
}

func (s *Storage) FormattedImages(
	ctx context.Context,
	imageIDs []int,
	formatName string,
) (map[int]Image, error) {
	sqSelect := s.db.Select(
		schema.ImageTableIDCol,
		schema.ImageTableWidthCol,
		schema.ImageTableHeightCol,
		schema.ImageTableFilesizeCol,
		schema.ImageTableFilepathCol,
		schema.ImageTableDirCol,
		schema.ImageFormattedTableImageIDCol,
	).
		From(schema.ImageTable).
		Join(
			schema.ImageFormattedTable,
			goqu.On(schema.ImageTableIDCol.Eq(schema.ImageFormattedTableImageFormattedIDCol)),
		).
		Where(
			schema.ImageFormattedTableImageIDCol.In(imageIDs),
			schema.ImageFormattedTableFormatCol.Eq(formatName),
		)

	rows, err := sqSelect.Executor().QueryContext(ctx) //nolint:sqlclosecheck // Deferred util.Close handles rows.
	if errors.Is(err, sql.ErrNoRows) {
		return make(map[int]Image), nil
	}

	if err != nil {
		return nil, fmt.Errorf("storage.FormattedImages: query rows: %w", err)
	}

	defer util.Close(rows)

	result := make(map[int]Image, len(imageIDs))

	for rows.Next() {
		var (
			img        Image
			srcImageID int
		)

		err = rows.Scan(
			&img.id,
			&img.width,
			&img.height,
			&img.filesize,
			&img.filepath,
			&img.dir,
			&srcImageID,
		)
		if err != nil {
			return nil, fmt.Errorf("storage.FormattedImages: scan row: %w", err)
		}

		err = s.populateSrc(ctx, &img)
		if err != nil {
			return nil, err
		}

		result[srcImageID] = img
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("storage.FormattedImages: iterate rows: %w", err)
	}

	for _, imageID := range imageIDs {
		_, ok := result[imageID]
		if !ok {
			formattedImageID, err := s.doFormatImage(ctx, imageID, formatName)
			if err != nil {
				return nil, err
			}

			img, err := s.Image(ctx, formattedImageID)
			if err != nil {
				return nil, err
			}

			result[imageID] = *img
		}
	}

	return result, nil
}

func (s *Storage) ListBrokenImages(ctx context.Context, dirName, lastKey string, out io.Writer) error {
	dir := s.dir(dirName)
	if dir == nil {
		return fmt.Errorf(storageNameErrorFormat, errDirNotFound, dirName)
	}

	var isLastPage bool

	for !isLastPage {
		if _, err := fmt.Fprintf(out,
			"Fetch next `%d` from `%s`\n",
			listBrokenImagesPerPage,
			lastKey,
		); err != nil {
			return fmt.Errorf("storage.ListBrokenImages: Fprintf: %w", err)
		}

		var sts []struct {
			Filepath string `db:"filepath"`
		}

		err := s.db.Select(schema.ImageTableFilepathCol).
			From(schema.ImageTable).
			Where(
				schema.ImageTableDirCol.Eq(dirName),
				schema.ImageTableFilepathCol.Gt(lastKey),
			).
			Order(schema.ImageTableFilepathCol.Asc()).
			Limit(listBrokenImagesPerPage).
			ScanStructsContext(ctx, &sts)
		if err != nil {
			return fmt.Errorf("storage.ListBrokenImages: scan rows: %w", err)
		}

		isLastPage = len(sts) < listBrokenImagesPerPage

		for _, st := range sts {
			lastKey = st.Filepath

			exists, err := s.keyExists(ctx, dir, st.Filepath)
			if err != nil {
				return err
			}

			if !exists {
				if _, writeErr := fmt.Fprintln(out, st.Filepath); writeErr != nil {
					return fmt.Errorf("storage.ListBrokenImages: Fprintln: %w", writeErr)
				}
			}
		}
	}

	return nil
}

func (s *Storage) ListUnlinkedObjects(
	ctx context.Context, dirName string, moveToLostAndFound bool, offset string, out io.Writer,
) error {
	dir := s.dir(dirName)
	if dir == nil {
		return fmt.Errorf(storageNameErrorFormat, errDirNotFound, dirName)
	}

	s3Client, err := s.s3Client(ctx)
	if err != nil {
		return err
	}

	bucket := dir.Bucket()

	foundLostImages := make(map[int64][]string)

	var marker *string
	if offset != "" {
		marker = &offset
	}

	paginator := s3.NewListObjectsV2Paginator(s3Client, &s3.ListObjectsV2Input{
		Bucket:            &bucket,
		ContinuationToken: marker,
	})

	for paginator.HasMorePages() {
		var id int64

		output, err := paginator.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("storage.ListUnlinkedObjects: NextPage: %w", err)
		}

		for _, item := range output.Contents {
			success, err := s.db.Select(schema.ImageTableIDCol).
				From(schema.ImageTable).
				Where(
					schema.ImageTableDirCol.Eq(dirName),
					schema.ImageTableFilepathCol.Eq(*item.Key),
				).
				ScanValContext(ctx, &id)
			if err != nil {
				return fmt.Errorf("storage.ListUnlinkedObjects: scan result: %w", err)
			}

			if !success {
				if err := s.reportUnlinked(
					ctx,
					dirName,
					dir,
					item,
					foundLostImages,
					moveToLostAndFound,
					out,
				); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func (s *Storage) ImageEXIF(
	ctx context.Context,
	id int,
) (map[string]map[string]any, error) {
	var exifStr sql.NullString

	success, err := s.db.Select(schema.ImageTableEXIFCol).
		From(schema.ImageTable).
		Where(schema.ImageTableIDCol.Eq(id)).
		ScanValContext(ctx, &exifStr)
	if err != nil {
		return nil, fmt.Errorf("storage.ImageEXIF: scan result: %w", err)
	}

	if !success {
		return nil, ErrImageNotFound
	}

	if !exifStr.Valid || exifStr.String == "" {
		return nil, nil //nolint:nilnil // Missing EXIF is allowed.
	}

	var exif map[string]map[string]any

	err = json.Unmarshal([]byte(exifStr.String), &exif)
	if err != nil {
		logging.Warnf("failed to unmarshal exif json of `%d`: %s", id, err.Error())

		return nil, nil //nolint:nilnil // Ignore malformed EXIF after logging it.
	}

	return exif, nil
}

func (s *Storage) Sampler() *sampler.Sampler {
	return s.sampler
}

func (s *Storage) populateSrc(ctx context.Context, img *Image) error {
	dir := s.dir(img.dir)
	if dir == nil {
		return fmt.Errorf(storageNameErrorFormat, errDirNotFound, img.dir)
	}

	bucket := dir.Bucket()

	s3Client, err := s.s3Client(ctx)
	if err != nil {
		return err
	}

	opts := s3Client.Options()

	endpoint, err := s3Client.Options().EndpointResolverV2.ResolveEndpoint(ctx, s3.EndpointParameters{
		Bucket:         &bucket,
		Region:         aws.String(opts.Region),
		ForcePathStyle: aws.Bool(opts.UsePathStyle),
	})
	if err != nil {
		return fmt.Errorf("storage.populateSrc: ResolveEndpoint: %w", err)
	}

	uri := endpoint.URI

	uri.Path += "/" + img.filepath

	if len(s.config.SrcOverride.Host) > 0 {
		uri.Host = s.config.SrcOverride.Host
	}

	if len(s.config.SrcOverride.Scheme) > 0 {
		uri.Scheme = s.config.SrcOverride.Scheme
	}

	img.src = uri.String()

	return nil
}

func (s *Storage) dir(dirName string) *Dir {
	dir, ok := s.dirs[dirName]
	if ok {
		return dir
	}

	return nil
}

// s3Client returns the shared S3 client, building it on first use.
//
// It used to be built per call, and it is called from a dozen places - several of them once per
// image and per format - so a page of thumbnails loaded the AWS config, parsed the endpoint and
// constructed a credentials cache that many times over. The client is safe for concurrent use, and
// the context only matters while the config is being loaded: requests carry their own.
//
// A failure is not cached, so a build that fails is retried by the next caller rather than
// disabling the storage for the lifetime of the process.
func (s *Storage) s3Client(ctx context.Context) (*s3.Client, error) {
	s.s3ClientMutex.Lock()
	defer s.s3ClientMutex.Unlock()

	if s.s3ClientValue != nil {
		return s.s3ClientValue, nil
	}

	client, err := s.newS3Client(ctx)
	if err != nil {
		return nil, err
	}

	s.s3ClientValue = client

	return client, nil
}

func (s *Storage) newS3Client(ctx context.Context) (*s3.Client, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(s.config.S3.Region))
	if err != nil {
		return nil, fmt.Errorf("storage.newS3Client: LoadDefaultConfig: %w", err)
	}

	endpointURL, err := url.Parse(s.config.S3.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("storage.newS3Client: Parse: %w", err)
	}

	cfg.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
	cfg.Credentials = aws.NewCredentialsCache(
		credentials.NewStaticCredentialsProvider(
			s.config.S3.Credentials.Key,
			s.config.S3.Credentials.Secret,
			"",
		),
	)

	return s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = s.config.S3.UsePathStyleEndpoint
		o.EndpointResolverV2 = &Resolver{URL: endpointURL}
	}), nil
}

func getCropSuffix(i schema.ImageRow) string {
	result := ""

	if i.CropWidth <= 0 || i.CropHeight <= 0 {
		return result
	}

	return fmt.Sprintf(
		"_%04x%04x%04x%04x",
		i.CropLeft,
		i.CropTop,
		i.CropWidth,
		i.CropHeight,
	)
}

func fileNameWithoutExtension(fileName string) string {
	base, _, _ := strings.CutLast(fileName, ".")

	return base
}

func (s *Storage) doFormatImage(
	ctx context.Context,
	imageID int,
	formatName string,
) (int, error) {
	// find source image
	var iRow schema.ImageRow

	success, err := s.db.Select(
		schema.ImageTableIDCol,
		schema.ImageTableWidthCol,
		schema.ImageTableHeightCol,
		schema.ImageTableFilepathCol,
		schema.ImageTableDirCol,
		schema.ImageTableCropLeftCol,
		schema.ImageTableCropTopCol,
		schema.ImageTableCropWidthCol,
		schema.ImageTableCropHeightCol,
	).
		From(schema.ImageTable).
		Where(schema.ImageTableIDCol.Eq(imageID)).
		ScanStructContext(ctx, &iRow)
	if err != nil {
		return 0, fmt.Errorf("storage.doFormatImage: scan result: %w", err)
	}

	if !success {
		return 0, ErrImageNotFound
	}

	dir := s.dir(iRow.Dir)
	if dir == nil {
		return 0, fmt.Errorf(storageNameErrorFormat, errDirNotFound, iRow.Dir)
	}

	bucket := dir.Bucket()

	s3Client, err := s.s3Client(ctx)
	if err != nil {
		return 0, err
	}

	object, err := s3Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &bucket,
		Key:    &iRow.Filepath,
	})
	if err != nil {
		return 0, fmt.Errorf("s3Client.GetObject(%s, %s): %w", bucket, iRow.Filepath, err)
	}

	defer util.Close(object.Body)

	mw := imagick.NewMagickWand()
	defer mw.Destroy()

	imgBytes, err := io.ReadAll(object.Body)
	if err != nil {
		return 0, fmt.Errorf("storage.doFormatImage: ReadAll: %w", err)
	}

	err = mw.ReadImageBlob(imgBytes)
	if err != nil {
		return 0, fmt.Errorf("storage.doFormatImage: ReadImageBlob: %w", err)
	}

	// format
	format := s.Format(formatName)
	if format == nil {
		return 0, fmt.Errorf(storageNameErrorFormat, errFormatNotFound, formatName)
	}

	if err := ctx.Err(); err != nil {
		return 0, fmt.Errorf("before format reservation: %w", err)
	}

	// Once reserved, the result is shared with other requests even if this caller disconnects.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), imageWriteTimeout)
	defer cancel()

	_, err = s.db.Insert(schema.ImageFormattedTable).Rows(goqu.Record{
		schema.ImageFormattedTableFormatColName:           formatName,
		schema.ImageFormattedTableImageIDColName:          imageID,
		schema.ImageFormattedTableStatusColName:           StatusProcessing,
		schema.ImageFormattedTableImageFormattedIDColName: nil,
	}).Executor().ExecContext(writeCtx)
	if err != nil {
		if !util.IsPgDuplicateKeyError(err) {
			return 0, fmt.Errorf("storage.doFormatImage: reserve format: %w", err)
		}

		return s.waitForFormattedImage(ctx, imageID, formatName)
	}

	formattedImageID, err := s.generateFormattedImage(writeCtx, iRow, formatName, mw, format)
	if err == nil {
		return formattedImageID, nil
	}

	// A write timeout must not prevent releasing the reservation. Preserve the original error.
	failureCtx, cancelFailure := context.WithTimeout(context.WithoutCancel(ctx), formatFailureTimeout)
	defer cancelFailure()

	_, markErr := s.db.Update(schema.ImageFormattedTable).
		Set(goqu.Record{schema.ImageFormattedTableStatusColName: StatusFailed}).
		Where(
			schema.ImageFormattedTableFormatCol.Eq(formatName),
			schema.ImageFormattedTableImageIDCol.Eq(imageID),
			schema.ImageFormattedTableStatusCol.Eq(StatusProcessing),
		).Executor().ExecContext(failureCtx)
	if markErr != nil {
		return 0, errors.Join(err, fmt.Errorf("mark format as failed: %w", markErr))
	}

	return 0, err
}

func (s *Storage) generateFormattedImage(
	ctx context.Context,
	iRow schema.ImageRow,
	formatName string,
	mw *imagick.MagickWand,
	format *sampler.Format,
) (int, error) {
	crop := sampler.Crop{
		Left:   int(iRow.CropLeft),
		Top:    int(iRow.CropTop),
		Width:  int(iRow.CropWidth),
		Height: int(iRow.CropHeight),
	}

	converted, err := s.sampler.ConvertImage(mw, crop, *format)
	if err != nil {
		return 0, fmt.Errorf("storage.doFormatImage: ConvertImage: %w", err)
	}

	if converted != mw {
		defer converted.Destroy()
	}

	formattedImageID, err := s.saveFormattedImage(ctx, formatName, iRow, converted, format, getCropSuffix(iRow))
	if err != nil {
		return 0, err
	}

	result, err := s.db.Update(schema.ImageFormattedTable).
		Set(goqu.Record{
			schema.ImageFormattedTableImageFormattedIDColName: formattedImageID,
			schema.ImageFormattedTableStatusColName:           StatusDefault,
		}).
		Where(
			schema.ImageFormattedTableFormatCol.Eq(formatName),
			schema.ImageFormattedTableImageIDCol.Eq(iRow.ID),
			schema.ImageFormattedTableStatusCol.Eq(StatusProcessing),
		).Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("save formatted image: %w", err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("check formatted image update: %w", err)
	}

	if affected == 0 {
		return 0, errFailedToFormatImage
	}

	return formattedImageID, nil
}

func (s *Storage) generateLockWrite(
	ctx context.Context,
	dirName string,
	options GenerateOptions,
	width, height int,
	callback func(string) error,
) (int, error) {
	var (
		insertAttemptException error
		imageID                = 0
	)

	for attemptIndex := range maxInsertAttempts {
		insertAttemptException = s.incDirCounter(ctx, dirName)
		if insertAttemptException == nil {
			opt := options
			opt.Index = indexByAttempt(attemptIndex)

			var destFileName string

			destFileName, insertAttemptException = s.createImagePath(ctx, dirName, opt)
			if insertAttemptException == nil {
				var (
					id      int64
					success bool
				)

				// store to db
				success, insertAttemptException = s.db.Insert(schema.ImageTable).Rows(goqu.Record{
					schema.ImageTableWidthColName:      width,
					schema.ImageTableHeightColName:     height,
					schema.ImageTableDirColName:        dirName,
					schema.ImageTableFilesizeColName:   0,
					schema.ImageTableFilepathColName:   destFileName,
					schema.ImageTableDateAddColName:    goqu.Func("NOW"),
					schema.ImageTableCropLeftColName:   0,
					schema.ImageTableCropTopColName:    0,
					schema.ImageTableCropWidthColName:  0,
					schema.ImageTableCropHeightColName: 0,
					schema.ImageTableS3ColName:         true,
				}).
					Returning(schema.ImageTableIDCol).
					Executor().ScanValContext(ctx, &id)
				if insertAttemptException == nil {
					if success {
						insertAttemptException = callback(destFileName)

						imageID = int(id)
					} else {
						insertAttemptException = errNoRowsReturned
					}
				}
			}
		}

		if insertAttemptException == nil {
			break
		}
	}

	return imageID, insertAttemptException
}

func (s *Storage) incDirCounter(ctx context.Context, dirName string) error {
	res, err := s.db.Update(schema.ImageDirTable).
		Set(goqu.Record{
			schema.ImageDirTableCountColName: goqu.L("? + 1", schema.ImageDirTableCountCol),
		}).
		Where(schema.ImageDirTableDirCol.Eq(dirName)).
		Executor().ExecContext(ctx)
	if err != nil {
		return fmt.Errorf("storage.incDirCounter: execute statement: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("storage.incDirCounter: read affected row count: %w", err)
	}

	if affected <= 0 {
		_, err = s.db.Insert(schema.ImageDirTable).Rows(goqu.Record{
			schema.ImageDirTableDirColName:   dirName,
			schema.ImageDirTableCountColName: 1,
		}).Executor().ExecContext(ctx)
		if err != nil {
			return fmt.Errorf("storage.incDirCounter: execute statement: %w", err)
		}
	}

	return nil
}

func (s *Storage) dirCounter(ctx context.Context, dirName string) (int, error) {
	var result int

	success, err := s.db.Select(schema.ImageDirTableCountCol).
		From(schema.ImageDirTable).
		Where(schema.ImageDirTableDirCol.Eq(dirName)).
		ScanValContext(ctx, &result)
	if err != nil {
		return 0, fmt.Errorf("storage.dirCounter: scan result: %w", err)
	}

	if !success {
		return 0, sql.ErrNoRows
	}

	return result, nil
}

func indexByAttempt(attempt int) int {
	const powBase = 10

	random := rand.New(rand.NewSource(time.Now().UnixNano())) //nolint:gosec // Randomize filename collision retries.

	float := float64(attempt)
	minVal := int(math.Pow(powBase, float-1))
	maxVal := int(math.Pow(powBase, float) - 1)

	return random.Intn(maxVal-minVal+1) + minVal
}

func (s *Storage) createImagePath(
	ctx context.Context,
	dirName string,
	options GenerateOptions,
) (string, error) {
	dir := s.dir(dirName)
	if dir == nil {
		return "", fmt.Errorf(storageNameErrorFormat, errDirNotFound, dirName)
	}

	namingStrategy := dir.NamingStrategy()

	c, err := s.dirCounter(ctx, dirName)
	if err != nil {
		return "", err
	}

	options.Count = c

	if len(options.Extension) == 0 {
		options.Extension = defaultExtension
	}

	return namingStrategy.Generate(options), nil
}

// doImagickOperation downloads the stored original, runs callback against it, and - only when
// callback reports changed=true - re-uploads the result in place and flushes cached formatted
// variants. A callback that decides not to modify the image (e.g. StripEXIFIfContains finding no
// match) returns changed=false to skip the write entirely.
func (s *Storage) doImagickOperation(
	ctx context.Context,
	imageID int,
	callback func(*imagick.MagickWand) (bool, error),
) error {
	var img schema.ImageRow

	success, err := s.db.Select(schema.ImageTableDirCol, schema.ImageTableFilepathCol).
		From(schema.ImageTable).
		Where(schema.ImageTableIDCol.Eq(imageID)).
		ScanStructContext(ctx, &img)
	if err != nil {
		return fmt.Errorf("storage.doImagickOperation: scan result: %w", err)
	}

	if !success {
		return ErrImageNotFound
	}

	dir := s.dir(img.Dir)
	if dir == nil {
		return fmt.Errorf(storageNameErrorFormat, errDirNotFound, img.Dir)
	}

	mw := imagick.NewMagickWand()
	defer mw.Destroy()

	s3Client, err := s.s3Client(ctx)
	if err != nil {
		return err
	}

	bucket := dir.Bucket()
	fpath := img.Filepath

	object, err := s3Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &bucket,
		Key:    &fpath,
	})
	if err != nil {
		return fmt.Errorf("storage.doImagickOperation: GetObject: %w", err)
	}

	imgBytes, err := io.ReadAll(object.Body)
	if err != nil {
		return fmt.Errorf("storage.doImagickOperation: ReadAll: %w", err)
	}

	err = mw.ReadImageBlob(imgBytes)
	if err != nil {
		return fmt.Errorf("storage.doImagickOperation: ReadImageBlob: %w", err)
	}

	changed, err := callback(mw)
	if err != nil {
		return err
	}

	if !changed {
		return nil
	}

	blob, err := mw.GetImagesBlob()
	if err != nil {
		return fmt.Errorf("storage.doImagickOperation: GetImagesBlob: %w", err)
	}

	blobReader := bytes.NewReader(blob)

	contentType, err := sampler.ImagickFormatContentType(mw.GetImageFormat())
	if err != nil {
		return fmt.Errorf("storage.doImagickOperation: ImagickFormatContentType: %w", err)
	}

	ctx = context.WithoutCancel(ctx)

	_, err = s3Client.PutObject(ctx, &s3.PutObjectInput{
		Key:         &fpath,
		Body:        blobReader,
		Bucket:      &bucket,
		ACL:         types.ObjectCannedACLPublicRead,
		ContentType: &contentType,
	})
	if err != nil {
		return fmt.Errorf("storage.doImagickOperation: PutObject: %w", err)
	}

	return s.Flush(ctx, FlushOptions{
		Image: imageID,
	})
}

func (s *Storage) images(ctx context.Context, imageIDs []int) (map[int]Image, error) {
	sqSelect := s.db.Select(schema.ImageTableIDCol, schema.ImageTableWidthCol, schema.ImageTableHeightCol,
		schema.ImageTableFilesizeCol, schema.ImageTableFilepathCol, schema.ImageTableDirCol).
		From(schema.ImageTable).
		Where(schema.ImageTableIDCol.In(imageIDs))

	rows, err := sqSelect.Executor().QueryContext(ctx) //nolint:sqlclosecheck // Deferred util.Close handles rows.
	if errors.Is(err, sql.ErrNoRows) {
		return make(map[int]Image), nil
	}

	if err != nil {
		return nil, fmt.Errorf("storage.images: query rows: %w", err)
	}

	defer util.Close(rows)

	result := make(map[int]Image)

	for rows.Next() {
		var img Image

		err = rows.Scan(&img.id, &img.width, &img.height, &img.filesize, &img.filepath, &img.dir)
		if err != nil {
			return nil, fmt.Errorf("storage.images: scan row: %w", err)
		}

		err = s.populateSrc(ctx, &img)
		if err != nil {
			return nil, err
		}

		result[int(img.id)] = img
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("storage.images: iterate rows: %w", err)
	}

	return result, nil
}

func (s *Storage) keyExists(ctx context.Context, dir *Dir, key string) (bool, error) {
	s3Client, err := s.s3Client(ctx)
	if err != nil {
		return false, err
	}

	bucket := dir.Bucket()

	_, err = s3Client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: &bucket,
		Key:    &key,
	})
	if err == nil {
		return true, nil
	}

	_, notFound := errors.AsType[*types.NotFound](err)

	_, noSuchKey := errors.AsType[*types.NoSuchKey](err)
	if notFound || noSuchKey {
		return false, nil
	}

	return false, fmt.Errorf("head object %s/%s: %w", bucket, key, err)
}

func (s *Storage) getObjectBytes(ctx context.Context, bucket, key string) ([]byte, error) {
	s3Client, err := s.s3Client(ctx)
	if err != nil {
		return nil, err
	}

	object, err := s3Client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &bucket,
		Key:    &key,
	})
	if err != nil {
		return nil, fmt.Errorf("storage.getObjectBytes: GetObject: %w", err)
	}

	objectBytes, err := io.ReadAll(object.Body)
	if err != nil {
		return nil, fmt.Errorf("storage.getObjectBytes: ReadAll: %w", err)
	}

	return objectBytes, nil
}

func (s *Storage) isObjectBytesEqual(
	ctx context.Context, bucket, key string, expectedBytes []byte,
) (bool, error) {
	actualBytes, err := s.getObjectBytes(ctx, bucket, key)
	if err != nil {
		return false, err
	}

	return bytes.Equal(actualBytes, expectedBytes), nil
}

func (s *Storage) reportUnlinked(
	ctx context.Context,
	dirName string,
	dir *Dir,
	item types.Object,
	foundLostImages map[int64][]string,
	moveToLostAndFound bool,
	out io.Writer,
) error {
	bucket := dir.Bucket()

	if _, writeErr := fmt.Fprintf(out, "\n%s (%v bytes)\n", *item.Key, *item.Size); writeErr != nil {
		return fmt.Errorf("storage.reportUnlinked: Fprintf: %w", writeErr)
	}

	previous := foundLostImages[*item.Size]

	var (
		prefix       string
		sameSizeKeys []string
	)

	err := s.db.Select(schema.ImageTableFilepathCol).
		From(schema.ImageTable).
		Where(
			schema.ImageTableDirCol.Eq(dirName),
			schema.ImageTableFilesizeCol.Eq(*item.Size),
		).
		Limit(maxSameSizeObjectsToFetch).
		ScanValsContext(ctx, &sameSizeKeys)
	if err != nil {
		return fmt.Errorf("storage.reportUnlinked: scan rows: %w", err)
	}

	lostSameSizeKeys, nonLostSameKeys, itemBytes, err := s.compareSameSizeObjects(ctx, dir, bucket, sameSizeKeys, item)
	if err != nil {
		return err
	}

	if len(lostSameSizeKeys) > 0 {
		if err := writeImageKeys(out, "Found same size keys lost objects:", "", lostSameSizeKeys); err != nil {
			return err
		}
	} else {
		if _, writeErr := fmt.Fprintln(out, "No same size keys lost objects found"); writeErr != nil {
			return fmt.Errorf("storage.reportUnlinked: Fprintln: %w", writeErr)
		}

		switch {
		case len(nonLostSameKeys) > 0:
			if err := writeImageKeys(out, "But found some equal VALID images:", "- ", nonLostSameKeys); err != nil {
				return err
			}

			prefix = "lost-and-has-valid-copy/"

		case len(previous) > 0:
			if err := s.reportLostCopies(ctx, item, itemBytes, previous, bucket, out); err != nil {
				return err
			}
		default:
			prefix = "lost-and-found/"
		}
	}

	key := *item.Key
	if moveToLostAndFound && prefix != "" && !strings.HasPrefix(key, prefix) {
		if err := s.moveWithPrefix(ctx, bucket, key, prefix, out); err != nil {
			return fmt.Errorf("moveWithPrefix(%s, %s, %s): %w", bucket, key, prefix, err)
		}

		// Later comparisons must read the object at its new location.
		key = prefix + key
	}

	foundLostImages[*item.Size] = append(previous, key)

	return nil
}

func (s *Storage) moveWithPrefix(
	ctx context.Context,
	bucket, key, prefix string,
	out io.Writer,
) error {
	copySource := bucket + "/" + key
	dest := prefix + key

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("storage.moveWithPrefix: %w", err)
	}

	s3Client, err := s.s3Client(ctx)
	if err != nil {
		return err
	}

	_, err = s3Client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:     &bucket,
		CopySource: &copySource,
		Key:        &dest,
		ACL:        types.ObjectCannedACLPublicRead,
	})
	if err != nil {
		return fmt.Errorf("storage.moveWithPrefix: CopyObject: %w", err)
	}

	// Finish the move once the copy has succeeded.
	deleteCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()

	_, err = s3Client.DeleteObject(deleteCtx, &s3.DeleteObjectInput{
		Bucket: &bucket,
		Key:    &key,
	})
	if err != nil {
		return fmt.Errorf("storage.moveWithPrefix: DeleteObject: %w", err)
	}

	_, err = fmt.Fprintf(out, "was MOVED from `%s` to `%s`\n", copySource, dest)

	return errutil.Wrap(err, "storage.moveWithPrefix: Fprintf")
}

func (s *Storage) addImageFromImagick(
	ctx context.Context,
	mw *imagick.MagickWand,
	dirName string,
	options GenerateOptions,
) (int, error) {
	var err error

	width := int(mw.GetImageWidth())
	height := int(mw.GetImageHeight())

	if width <= 0 || height <= 0 {
		return 0, fmt.Errorf("%w: (%v x %v)", errFailedToGetImageSize, width, height)
	}

	format := mw.GetImageFormat()

	options.Extension, err = sampler.ImagickFormatExtension(format)
	if err != nil {
		return 0, fmt.Errorf("storage.AddImageFromImagick: ImagickFormatExtension: %w", err)
	}

	dir := s.dir(dirName)
	if dir == nil {
		return 0, fmt.Errorf(storageNameErrorFormat, errDirNotFound, dirName)
	}

	blob, err := mw.GetImagesBlob()
	if err != nil {
		return 0, fmt.Errorf("storage.AddImageFromImagick: GetImagesBlob: %w", err)
	}

	id, err := s.generateLockWrite(
		ctx,
		dirName,
		options,
		width,
		height,
		func(fileName string) error {
			s3Client, err := s.s3Client(ctx)
			if err != nil {
				return err
			}

			blobReader := bytes.NewReader(blob)
			bucket := dir.Bucket()

			contentType, err := sampler.ImagickFormatContentType(mw.GetImageFormat())
			if err != nil {
				return fmt.Errorf("storage.AddImageFromImagick: ImagickFormatContentType: %w", err)
			}

			_, err = s3Client.PutObject(ctx, &s3.PutObjectInput{
				Key:         &fileName,
				Body:        blobReader,
				Bucket:      &bucket,
				ACL:         types.ObjectCannedACLPublicRead,
				ContentType: &contentType,
			})

			return errutil.Wrap(err, "storage.AddImageFromImagick: PutObject")
		},
	)
	if err != nil {
		return 0, err
	}

	filesize := len(blob)

	_, err = s.db.Update(schema.ImageTable).
		Set(goqu.Record{schema.ImageTableFilesizeColName: filesize}).
		Where(schema.ImageTableIDCol.Eq(id)).
		Executor().ExecContext(ctx)
	if err != nil {
		return 0, fmt.Errorf("storage.AddImageFromImagick: execute statement: %w", err)
	}

	return id, nil
}

func (s *Storage) saveFormattedImage(
	ctx context.Context,
	formatName string,
	iRow schema.ImageRow,
	mw *imagick.MagickWand,
	format *sampler.Format,
	cropSuffix string,
) (int, error) {
	newPath := strings.Join([]string{
		iRow.Dir,
		formatName,
		iRow.Filepath,
	}, "/")

	formatExt, err := format.FormatExtension()
	if err != nil {
		return 0, fmt.Errorf("resolve output extension: %w", err)
	}

	extension := formatExt
	if formatExt == "" {
		extension = strings.TrimLeft(filepath.Ext(newPath), ".")
	}

	formattedImageID, err := s.addImageFromImagick(
		ctx,
		mw,
		s.formattedImageDirName,
		GenerateOptions{
			Extension: extension,
			Pattern: filepath.Dir(
				newPath,
			) + "/" + fileNameWithoutExtension(
				filepath.Base(newPath),
			) + cropSuffix,
		},
	)
	if err != nil {
		return 0, err
	}

	return formattedImageID, nil
}

func (s *Storage) reportLostCopies(
	ctx context.Context,
	item types.Object,
	itemBytes []byte,
	previous []string,
	bucket string,
	out io.Writer,
) error {
	var (
		err       error
		lostEqual []string
	)

	if itemBytes == nil {
		itemBytes, err = s.getObjectBytes(ctx, bucket, *item.Key)
		if err != nil {
			return fmt.Errorf("getObjectBytes(%s, %s): %w", bucket, *item.Key, err)
		}
	}

	for _, key := range previous {
		if key == *item.Key {
			continue
		}

		equal, err := s.isObjectBytesEqual(ctx, bucket, key, itemBytes)
		if err != nil {
			return fmt.Errorf("isObjectBytesEqual(%s, %s): %w", bucket, key, err)
		}

		if equal {
			lostEqual = append(lostEqual, key)
		}
	}

	if len(lostEqual) > 0 {
		if err := writeImageKeys(out, "But found some equal LOST images:", "- ", lostEqual); err != nil {
			return err
		}
	}

	return nil
}

func (s *Storage) compareSameSizeObjects(
	ctx context.Context,
	dir *Dir,
	bucket string,
	sameSizeKeys []string,
	item types.Object,
) ([]string, []string, []byte, error) {
	var (
		lostSameSizeKeys, nonLostSameKeys []string
		itemBytes                         []byte
	)

	for _, sameSizeKey := range sameSizeKeys {
		exists, err := s.keyExists(ctx, dir, sameSizeKey)
		if err != nil {
			return nil, nil, nil, err
		}

		if !exists {
			lostSameSizeKeys = append(lostSameSizeKeys, sameSizeKey)

			continue
		}

		if itemBytes == nil {
			itemBytes, err = s.getObjectBytes(ctx, bucket, *item.Key)
			if err != nil {
				return nil, nil, nil, fmt.Errorf("getObjectBytes(%s, %s): %w", bucket, *item.Key, err)
			}
		}

		equal, err := s.isObjectBytesEqual(ctx, bucket, sameSizeKey, itemBytes)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("isObjectBytesEqual(%s, %s): %w", bucket, sameSizeKey, err)
		}

		if equal {
			nonLostSameKeys = append(nonLostSameKeys, sameSizeKey)
		}
	}

	return lostSameSizeKeys, nonLostSameKeys, itemBytes, nil
}

func (s *Storage) waitForFormattedImage(ctx context.Context, imageID int, formatName string) (int, error) {
	// Only the request that reserved the format can set its final status.
	for range maxInsertAttempts {
		var row schema.ImageFormattedRow

		success, err := s.db.Select(
			schema.ImageFormattedTableImageFormattedIDCol, schema.ImageFormattedTableStatusCol,
		).From(schema.ImageFormattedTable).
			Where(
				schema.ImageFormattedTableImageIDCol.Eq(imageID),
				schema.ImageFormattedTableFormatCol.Eq(formatName),
			).ScanStructContext(ctx, &row)
		if err != nil {
			return 0, fmt.Errorf("read format status: %w", err)
		}

		if !success {
			return 0, ErrImageNotFound
		}

		if row.Status != StatusProcessing {
			// Older versions marked successful rows as failed despite saving a valid image ID.
			if row.ImageFormattedID.Valid {
				return int(row.ImageFormattedID.Int32), nil
			}

			break
		}

		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("wait for formatted image: %w", ctx.Err())
		case <-time.After(time.Second):
		}
	}

	return 0, fmt.Errorf("doFormatImage(%d, %s): %w", imageID, formatName, errFailedToFormatImage)
}

func (s *Storage) formattedImagesQuery(options FlushOptions) *goqu.SelectDataset {
	sqSelect := s.db.Select(schema.ImageFormattedTableImageIDCol, schema.ImageFormattedTableFormatCol,
		schema.ImageFormattedTableImageFormattedIDCol).
		From(schema.ImageFormattedTable)

	if len(options.Format) > 0 {
		sqSelect = sqSelect.Where(schema.ImageFormattedTableFormatCol.Eq(options.Format))
	}

	if options.Image > 0 {
		sqSelect = sqSelect.Where(schema.ImageFormattedTableImageIDCol.Eq(options.Image))
	}

	if len(options.Ext) > 0 {
		sqSelect = sqSelect.
			Join(
				schema.ImageTable,
				goqu.On(schema.ImageFormattedTableImageFormattedIDCol.Eq(schema.ImageTableIDCol)),
			).
			Where(schema.ImageTableFilepathCol.ILike("%." + options.Ext))
	}

	if options.Limit > 0 {
		sqSelect = sqSelect.Limit(options.Limit)
	}

	return sqSelect
}

func writeImageKeys(out io.Writer, header, prefix string, keys []string) error {
	if _, err := fmt.Fprintln(out, header); err != nil {
		return fmt.Errorf("write image list heading: %w", err)
	}

	for _, key := range keys {
		if _, err := fmt.Fprintln(out, prefix+key); err != nil {
			return fmt.Errorf("write image key: %w", err)
		}
	}

	return nil
}
