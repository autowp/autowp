package pictures

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/hosts"
	"github.com/autowp/goautowp/internal/image/sampler"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/itemofday"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/telegram"
	"github.com/autowp/goautowp/internal/transport/grpc/picturemapper"
	"github.com/autowp/goautowp/internal/transport/http/httperrors"
	"github.com/autowp/goautowp/internal/transport/picturevalidation"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"github.com/autowp/goautowp/internal/validation"
	"github.com/gabriel-vasile/mimetype"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"golang.org/x/text/language"
)

const (
	pictureFileField      = "file"
	pictureNameField      = "name"
	pictureSourceURLField = "source_url"

	invalidFieldKey = "invalid"

	responseStatus = "status"
)

type ItemOfDayCache interface {
	FlushItemOfDayCacheByPictureID(ctx context.Context, pictureID int64) error
}

type InboxBrandsCache interface {
	Flush(ctx context.Context) error
}

type Server struct {
	auth                 *authn.Service
	picturesRepository   *pictures.Repository
	pictureNameFormatter *pictures.PictureNameFormatter
	hostManager          *hosts.Manager
	imageStorage         *storage.Storage
	itemOfDay            *itemofday.Repository
	itemsRepository      *items.Repository
	usersRepository      *users.Repository
	commentsRepository   *comments.Repository
	telegramService      *telegram.Service
	itemOfDayCached      ItemOfDayCache
	inboxBrandsCached    InboxBrandsCache
}

type ServerDependencies struct {
	Auth                 *authn.Service
	PicturesRepository   *pictures.Repository
	PictureNameFormatter *pictures.PictureNameFormatter
	HostManager          *hosts.Manager
	ImageStorage         *storage.Storage
	ItemOfDay            *itemofday.Repository
	ItemsRepository      *items.Repository
	UsersRepository      *users.Repository
	CommentsRepository   *comments.Repository
	TelegramService      *telegram.Service
	ItemOfDayCached      ItemOfDayCache
	InboxBrandsCached    InboxBrandsCache
}

func NewServer(deps ServerDependencies) *Server {
	return &Server{
		auth:                 deps.Auth,
		picturesRepository:   deps.PicturesRepository,
		pictureNameFormatter: deps.PictureNameFormatter,
		hostManager:          deps.HostManager,
		imageStorage:         deps.ImageStorage,
		itemOfDay:            deps.ItemOfDay,
		itemsRepository:      deps.ItemsRepository,
		usersRepository:      deps.UsersRepository,
		commentsRepository:   deps.CommentsRepository,
		telegramService:      deps.TelegramService,
		itemOfDayCached:      deps.ItemOfDayCached,
		inboxBrandsCached:    deps.InboxBrandsCached,
	}
}

type PicturePostForm struct {
	File             *multipart.FileHeader `form:"file"`
	Comment          string                `form:"comment"            json:"comment"`
	ItemID           int64                 `form:"item_id"            json:"item_id"`
	ReplacePictureID int64                 `form:"replace_picture_id" json:"replace_picture_id"`
	PerspectiveID    int32                 `form:"perspective_id"     json:"perspective_id"`
	AuthorID         int64                 `form:"author_id"          json:"author_id"`
	LicenseID        int32                 `form:"license_id"         json:"license_id"`
	SourceURL        string                `form:"source_url"         json:"source_url"`
}

func (s *PicturePostForm) Validate() (map[string]map[string]string, error) {
	var (
		result   = make(map[string]map[string]string)
		problems []string
		err      error
	)

	commentInputFilter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.StringLength{Max: comments.MaxMessageLength},
		},
	}

	s.Comment, problems, err = commentInputFilter.IsValidString(s.Comment)
	if err != nil {
		return nil, fmt.Errorf("pictures.Validate: IsValidString: %w", err)
	}

	for _, fv := range problems {
		result["comment"]["commentInvalid"] = fv
	}

	sourceURL, urlProblems, err := picturevalidation.ValidateSourceURL(s.SourceURL)
	if err != nil {
		return nil, fmt.Errorf("pictures.Validate: ValidateSourceURL: %w", err)
	}

	s.SourceURL = sourceURL

	for _, fv := range urlProblems {
		result[pictureSourceURLField] = map[string]string{invalidFieldKey: fv}
	}

	license := pb.PictureLicense(s.LicenseID)
	if !picturevalidation.ValidLicense(license) {
		result["license_id"] = map[string]string{invalidFieldKey: "unknown license"}
	} else if picturevalidation.LicenseRequiresSourceURL(license) && sourceURL == "" {
		result[pictureSourceURLField] = map[string]string{
			invalidFieldKey: "source_url is required for this licence",
		}
	}

	return result, nil
}

func (s *Server) SetupRouter(router *gin.Engine) {
	router.GET("/api/picture/random-picture", func(ctx *gin.Context) {
		s.handlePicture(ctx, pictures.OrderByRandom)
	})

	router.GET("/api/picture/new-picture", func(ctx *gin.Context) {
		s.handlePicture(ctx, pictures.OrderByAcceptDatetimeDesc)
	})

	router.GET("/api/picture/car-of-day-picture", func(ctx *gin.Context) {
		s.handleItemOfDayPicture(ctx)
	})

	router.POST("/api/picture", func(ctx *gin.Context) {
		s.handlePicturePOST(ctx)
	})
}

func (s *Server) handlePicturePOST(ctx *gin.Context) {
	userCtx, err := s.auth.ValidateREST(ctx)
	if err != nil {
		s.auth.RESTError(ctx, err)

		return
	}

	if userCtx.UserID == 0 {
		ctx.Status(http.StatusForbidden)

		return
	}

	var values PicturePostForm
	if err := ctx.ShouldBindWith(&values, binding.FormMultipart); err != nil {
		ctx.JSON(http.StatusBadRequest, httperrors.BadRequestResponse{
			InvalidParams: map[string]map[string]string{"comment": {
				invalidFieldKey: err.Error(),
			}},
		})

		return
	}

	if values.ItemID == 0 && values.ReplacePictureID == 0 {
		ctx.JSON(http.StatusBadRequest, httperrors.BadRequestResponse{
			InvalidParams: map[string]map[string]string{"item_id": {
				invalidFieldKey: "item_id or replace_picture_id is required",
			}},
		})

		return
	}

	if values.File == nil {
		ctx.String(http.StatusInternalServerError, "file not provided")

		return
	}

	if values.File.Size > pictures.ImageMaxFileSize {
		ctx.JSON(http.StatusBadRequest, httperrors.BadRequestResponse{
			InvalidParams: map[string]map[string]string{pictureFileField: {
				httperrors.FileFilesSizeTooBig: fmt.Sprintf(
					"All files in sum should have a maximum size of '%d' but '%d' were detected",
					pictures.ImageMaxFileSize, values.File.Size,
				),
			}},
		})

		return
	}

	handle, err := values.File.Open()
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}
	defer util.Close(handle)

	mime, err := mimetype.DetectReader(handle)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	allowedMimes := []string{
		sampler.ContentTypeImageJPEG,
		sampler.ContentTypeImagePNG,
		sampler.ContentTypeImageWebP,
		sampler.ContentTypeImageAVIF,
	}

	mimeIsAllowed := slices.ContainsFunc(allowedMimes, mime.Is)

	if !mimeIsAllowed {
		ctx.JSON(http.StatusBadRequest, httperrors.BadRequestResponse{
			InvalidParams: map[string]map[string]string{pictureFileField: {
				httperrors.FileIsImageFalseType: fmt.Sprintf(
					"File is no image, '%s' detected",
					mime.String(),
				),
			}},
		})

		return
	}

	_, err = handle.Seek(0, 0)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	problems, err := values.Validate()
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	if len(problems) > 0 {
		ctx.JSON(http.StatusBadRequest, httperrors.BadRequestResponse{
			InvalidParams: problems,
		})

		return
	}

	ctxWithoutCancel := context.WithoutCancel(ctx)

	license := picturemapper.LicenseFromProto(pb.PictureLicense(values.LicenseID))

	pictureID, err := s.picturesRepository.AddPictureFromReader(ctxWithoutCancel, handle, pictures.UploadOptions{
		UserID:           userCtx.UserID,
		RemoteAddr:       ctx.ClientIP(),
		ItemID:           values.ItemID,
		PerspectiveID:    values.PerspectiveID,
		ReplacePictureID: values.ReplacePictureID,
		AuthorID:         values.AuthorID,
		License:          license,
		SourceURL:        values.SourceURL,
	})
	if err != nil {
		if errors.Is(err, pictures.ErrInvalidImage) {
			ctx.JSON(http.StatusBadRequest, httperrors.BadRequestResponse{
				InvalidParams: map[string]map[string]string{pictureFileField: {
					"invalidImage": err.Error(),
				}},
			})

			return
		}

		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	// increment uploads counter
	err = s.usersRepository.IncrementUploads(ctxWithoutCancel, userCtx.UserID)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	// add comment
	if len(values.Comment) > 0 {
		_, err = s.commentsRepository.Add(ctx, comments.AddOptions{
			TypeID:     schema.CommentMessageTypeIDPictures,
			ItemID:     pictureID,
			UserID:     userCtx.UserID,
			Message:    values.Comment,
			RemoteAddr: ctx.ClientIP(),
		})
		if err != nil {
			ctx.String(http.StatusInternalServerError, err.Error())

			return
		}
	}

	err = s.commentsRepository.Subscribe(
		ctx,
		userCtx.UserID,
		schema.CommentMessageTypeIDPictures,
		pictureID,
	)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	err = s.telegramService.NotifyInbox(ctx, pictureID)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	err = s.itemOfDayCached.FlushItemOfDayCacheByPictureID(ctx, pictureID)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())
	}

	err = s.inboxBrandsCached.Flush(ctx)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())
	}

	ctx.JSON(http.StatusCreated, gin.H{
		"id": strconv.FormatInt(pictureID, 10),
	})
}

func (s *Server) detectLanguage(ctx *gin.Context) (string, error) {
	tags, _, err := language.ParseAcceptLanguage(ctx.Request.Header.Get("Accept-Language"))
	if err != nil {
		return "", fmt.Errorf("pictures.detectLanguage: ParseAcceptLanguage: %w", err)
	}

	lang := schema.EnglishLanguageCode

	if len(tags) > 0 {
		base, _ := tags[0].Base()
		lang = base.String()
	}

	return lang, nil
}

func (s *Server) handlePicture(ctx *gin.Context, orderBy pictures.OrderBy) {
	lang, err := s.detectLanguage(ctx)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	row, err := s.picturesRepository.Picture(ctx, &query.PictureListOptions{
		Status: schema.PictureStatusAccepted,
	}, &pictures.PictureFields{NameText: true}, orderBy)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	if err != nil {
		ctx.JSON(http.StatusOK, gin.H{
			responseStatus: false,
		})

		return
	}

	s.populatePicture(ctx, row, lang)
}

func (s *Server) handleItemOfDayPicture(ctx *gin.Context) {
	lang, err := s.detectLanguage(ctx)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	itemOfDay, err := s.itemOfDay.Current(ctx)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	var row *schema.PictureRow

	if itemOfDay.ItemID > 0 {
		carRow, err := s.itemsRepository.Item(ctx, &query.ItemListOptions{
			ItemID: itemOfDay.ItemID,
		}, &items.ItemFields{NameText: true})
		if err != nil && !errors.Is(err, items.ErrItemNotFound) {
			ctx.String(http.StatusInternalServerError, err.Error())

			return
		}

		if err == nil {
			for _, groupID := range []int32{schema.PerspectiveGroupAPI, 0} {
				filter := query.PictureListOptions{
					Status: schema.PictureStatusAccepted,
					PictureItem: &query.PictureItemListOptions{
						ItemParentCacheAncestor: &query.ItemParentCacheListOptions{
							ParentID: carRow.ID,
						},
					},
				}
				order := pictures.OrderByResolutionDesc

				if groupID > 0 {
					filter.PictureItem.PerspectiveGroupPerspective = &query.PerspectiveGroupPerspectiveListOptions{
						GroupID: groupID,
					}
					order = pictures.OrderByPerspectivesGroupPerspectives
				}

				row, err = s.picturesRepository.Picture(
					ctx,
					&filter,
					&pictures.PictureFields{NameText: true},
					order,
				)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					ctx.String(http.StatusInternalServerError, err.Error())

					return
				}

				if err == nil {
					break
				}
			}
		}
	}

	s.populatePicture(ctx, row, lang)
}

func (s *Server) populatePicture(ctx *gin.Context, row *schema.PictureRow, lang string) {
	if row == nil {
		ctx.JSON(http.StatusOK, gin.H{
			responseStatus: false,
		})

		return
	}

	if !row.ImageID.Valid {
		ctx.Status(http.StatusNotFound)

		return
	}

	imageInfo, err := s.imageStorage.Image(ctx, int(row.ImageID.Int64))
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	uri, err := s.hostManager.URIByLanguage(lang)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	namesData, err := s.picturesRepository.NameData(
		ctx,
		[]*schema.PictureRow{row},
		pictures.NameDataOptions{
			Language: lang,
		},
	)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	nameText, err := s.pictureNameFormatter.FormatText(namesData[row.ID], lang)
	if err != nil {
		ctx.String(http.StatusInternalServerError, err.Error())

		return
	}

	ctx.JSON(http.StatusOK, gin.H{
		responseStatus:   true,
		"url":            imageInfo.Src(),
		pictureNameField: nameText,
		"page":           frontend.PictureURL(uri, row.Identity),
	})
}
