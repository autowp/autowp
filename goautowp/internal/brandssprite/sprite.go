package brandssprite

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/image/sampler"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/util"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	transport "github.com/aws/smithy-go/endpoints"
	"gopkg.in/gographics/imagick.v3/imagick"
)

const (
	iconFormat    = "brandicon"
	ImageFilename = "brands.avif"
	CSSFilename   = "brands.css"
)

var (
	errBadStatus       = errors.New("bad status")
	errEmptyMagickWand = errors.New("empty magickWand returned")
	errNoBrands        = errors.New("no brands found to generate sprite")
)

type Resolver struct {
	URL *url.URL
}

func (r *Resolver) ResolveEndpoint(_ context.Context, params s3.EndpointParameters) (transport.Endpoint, error) {
	u := *r.URL
	u.Path += "/" + *params.Bucket

	return transport.Endpoint{
		URI: u,
	}, nil
}

func downloadFile(ctx context.Context, root *os.Root, name, url string) error {
	out, err := root.Create(name)
	if err != nil {
		return fmt.Errorf("brandssprite.downloadFile: Create: %w", err)
	}
	defer util.Close(out)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("brandssprite.downloadFile: NewRequestWithContext: %w", err)
	}

	resp, err := http.DefaultClient.Do(req) //nolint:bodyclose // Deferred util.Close handles the body.
	if err != nil {
		return fmt.Errorf("brandssprite.downloadFile: Do: %w", err)
	}

	defer util.Close(resp.Body)

	// Check server response
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %s", errBadStatus, resp.Status)
	}

	_, err = io.Copy(out, resp.Body)

	return errutil.Wrap(err, "brandssprite.downloadFile: Copy")
}

func Build(
	ctx context.Context, repository *items.Repository, imageStorage *storage.Storage,
	fileStorageConfig config.FileStorageConfig,
) error {
	list, _, err := repository.List(ctx, &query.ItemListOptions{
		TypeID:   []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDBrand},
		HasLogo:  true,
		Language: schema.EnglishLanguageCode,
	}, nil, items.OrderByName, false)
	if err != nil {
		return fmt.Errorf("brandssprite.Build: List: %w", err)
	}

	count := len(list)

	if count == 0 {
		return errNoBrands
	}

	format := imageStorage.Format(iconFormat)

	tmpDir, err := os.MkdirTemp("", "brands-sprite")
	if err != nil {
		return fmt.Errorf("brandssprite.Build: MkdirTemp: %w", err)
	}

	defer func() {
		if err := os.RemoveAll(tmpDir); err != nil {
			logging.Error(err)
		}
	}()

	root, err := os.OpenRoot(tmpDir)
	if err != nil {
		return fmt.Errorf("brandssprite.Build: OpenRoot: %w", err)
	}
	defer util.Close(root)

	mw := imagick.NewMagickWand()
	defer mw.Destroy()

	var pw *imagick.PixelWand

	if format.Background() != "" {
		pw = imagick.NewPixelWand()
		defer pw.Destroy()

		pw.SetColor(format.Background())

		err = mw.SetBackgroundColor(pw)
		if err != nil {
			return fmt.Errorf("brandssprite.Build: SetBackgroundColor: %w", err)
		}
	}

	index := 0
	css := make([]string, 0, len(list))

	width := int(math.Ceil(math.Sqrt(float64(count))))
	if width <= 0 {
		width = 1
	}

	for _, brand := range list {
		logging.Infof("Processing `%s`", brand.Catname.String)

		if !brand.LogoID.Valid {
			continue
		}

		img, err := imageStorage.FormattedImage(ctx, int(brand.LogoID.Int64), iconFormat)
		if err != nil {
			return fmt.Errorf("brandssprite.Build: FormattedImage: %w", err)
		}

		catname := strings.ReplaceAll(brand.Catname.String, ".", "_")
		filename := fmt.Sprintf("%d.png", index)

		err = downloadFile(ctx, root, filename, img.Src())
		if err != nil {
			return err
		}

		mwi := imagick.NewMagickWand()

		err = mwi.ReadImage(filepath.Join(tmpDir, filename))
		if err != nil {
			mwi.Destroy()

			return fmt.Errorf("brandssprite.Build: ReadImage: %w", err)
		}

		err = mw.AddImage(mwi)
		if err != nil {
			mwi.Destroy()

			return fmt.Errorf("brandssprite.Build: AddImage: %w", err)
		}

		mwi.Destroy()

		top := index / width
		left := index - top*width
		css = append(css, fmt.Sprintf(
			".brandicon.brandicon-%s {background-position: -%dpx -%dpx}",
			catname,
			1+(format.Width()+1+1)*left,
			1+(format.Height()+1+1)*top,
		))
		index++
	}

	destImg := filepath.Join(tmpDir, ImageFilename)

	logging.Info("Montage ...")

	dw := imagick.NewDrawingWand()
	defer dw.Destroy()

	mwr := mw.MontageImage(
		dw,
		fmt.Sprintf("%dx", width),
		"+1+1",
		imagick.MONTAGE_MODE_UNDEFINED,
		"0x0+0+0",
	)
	if mwr == nil {
		return errEmptyMagickWand
	}

	err = mwr.WriteImage(destImg)
	if err != nil {
		return fmt.Errorf("brandssprite.Build: WriteImage: %w", err)
	}

	logging.Info("Upload results ...")

	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(fileStorageConfig.S3.Region))
	if err != nil {
		return fmt.Errorf("brandssprite.Build: LoadDefaultConfig: %w", err)
	}

	endpointURL, err := url.Parse(fileStorageConfig.S3.Endpoint)
	if err != nil {
		return fmt.Errorf("brandssprite.Build: Parse: %w", err)
	}

	cfg.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
	cfg.Credentials = aws.NewCredentialsCache(
		credentials.NewStaticCredentialsProvider(
			fileStorageConfig.S3.Credentials.Key,
			fileStorageConfig.S3.Credentials.Secret,
			"",
		),
	)

	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.EndpointResolverV2 = &Resolver{URL: endpointURL}
		o.UsePathStyle = fileStorageConfig.S3.UsePathStyleEndpoint
	})

	var (
		imageKey       = ImageFilename
		cssKey         = CSSFilename
		cssContentType = "text/css"
	)

	imageContentType, err := sampler.ContentTypeByFilepath(ImageFilename)
	if err != nil {
		return fmt.Errorf("brandssprite.Build: ContentTypeByFilepath: %w", err)
	}

	handle, err := root.Open(ImageFilename)
	if err != nil {
		return fmt.Errorf("brandssprite.Build: Open: %w", err)
	}

	defer util.Close(handle)

	_, err = client.PutObject(ctx, &s3.PutObjectInput{
		Key:         &imageKey,
		Body:        handle,
		Bucket:      &fileStorageConfig.Bucket,
		ACL:         types.ObjectCannedACLPublicRead,
		ContentType: &imageContentType,
	})
	if err != nil {
		return fmt.Errorf("brandssprite.Build: PutObject: %w", err)
	}

	_, err = client.PutObject(ctx, &s3.PutObjectInput{
		Key:         &cssKey,
		Body:        bytes.NewReader([]byte(strings.Join(css, "\n"))),
		Bucket:      &fileStorageConfig.Bucket,
		ACL:         types.ObjectCannedACLPublicRead,
		ContentType: &cssContentType,
	})
	if err != nil {
		return fmt.Errorf("brandssprite.Build: PutObject: %w", err)
	}

	logging.Info("Brands sprite uploaded")

	return nil
}
