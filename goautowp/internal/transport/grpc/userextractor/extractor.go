package userextractor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/frontend"
	"github.com/autowp/goautowp/internal/image/storage"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/extraction"
	"github.com/autowp/goautowp/internal/transport/grpc/imagemapper"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"github.com/drexedam/gravatar"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	avatarSize      = 70
	avatarLargeSize = 270
)

type Extractor struct {
	imageStorage       userImageStorage
	picturesRepository userPictureCounts
}

type userImageStorage interface {
	Image(ctx context.Context, id int) (*storage.Image, error)
	FormattedImages(ctx context.Context, ids []int, formatName string) (map[int]storage.Image, error)
}

type userPictureCounts interface {
	AcceptedCountsByOwnerIDs(ctx context.Context, ids []int64) (map[int64]int32, error)
}

type userExtractionData struct {
	avatars map[int]storage.Image
	photos  map[int]storage.Image
	counts  map[int64]int32
}

func New(
	imageStorage *storage.Storage,
	picturesRepository *pictures.Repository,
) *Extractor {
	return &Extractor{
		imageStorage:       imageStorage,
		picturesRepository: picturesRepository,
	}
}

func (s *Extractor) Extract(
	ctx context.Context,
	row *schema.UsersRow,
	fields *pb.UserFields,
	currentUserID int64,
	currentUserRoles []string,
) (*pb.User, error) {
	result, err := s.ExtractRows(ctx, []schema.UsersRow{*row}, fields, currentUserID, currentUserRoles)
	if err != nil {
		return nil, err
	}

	return result[0], nil
}

func (s *Extractor) ExtractRows(
	ctx context.Context,
	rows []schema.UsersRow,
	fields *pb.UserFields,
	currentUserID int64,
	currentUserRoles []string,
) ([]*pb.User, error) {
	imageIDs := make(map[int]struct{})
	userIDs := make(map[int64]struct{})

	isAdmin := util.Contains(currentUserRoles, users.RoleAdmin)
	for _, row := range rows {
		if row.Deleted && !isAdmin {
			continue
		}

		userIDs[row.ID] = struct{}{}
		if row.Img != nil {
			imageIDs[*row.Img] = struct{}{}
		}
	}

	var (
		data    userExtractionData
		lookups []func(context.Context) error
	)

	// Photos depend on the successfully loaded avatars, including missing-image
	// recovery. Keep that chain together while counts load independently.
	if len(imageIDs) > 0 {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			data.avatars, err = s.formattedImages(ctx, slices.Sorted(maps.Keys(imageIDs)), "avatar")
			if err != nil {
				return err
			}

			if fields.GetPhoto() {
				data.photos, err = s.formattedImages(ctx, slices.Sorted(maps.Keys(data.avatars)), "photo")
			}

			return err
		})
	}

	if fields.GetPicturesAcceptedCount() && len(userIDs) > 0 {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			data.counts, err = s.picturesRepository.AcceptedCountsByOwnerIDs(ctx, slices.Sorted(maps.Keys(userIDs)))

			return errutil.Wrap(err, "userextractor.ExtractRows: AcceptedCountsByOwnerIDs")
		})
	}

	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, fmt.Errorf("userextractor.ExtractRows: %w", err)
	}

	result := make([]*pb.User, 0, len(rows))
	for idx := range rows {
		user, err := s.extract(ctx, &rows[idx], fields, currentUserID, currentUserRoles, data)
		if err != nil {
			return nil, err
		}

		result = append(result, user)
	}

	return result, nil
}

func (s *Extractor) formattedImages(ctx context.Context, ids []int, format string) (map[int]storage.Image, error) {
	if len(ids) == 0 {
		return make(map[int]storage.Image), nil
	}

	images, err := s.imageStorage.FormattedImages(ctx, ids, format)
	if !errors.Is(err, storage.ErrImageNotFound) {
		return images, errutil.Wrap(err, "userextractor.formattedImages: FormattedImages")
	}

	// Isolate stale image references using smaller batches. Healthy lists need just
	// one query, and one missing image does not force individual reads for every user.
	if len(ids) == 1 {
		return make(map[int]storage.Image), nil
	}

	middle := len(ids) / 2

	left, err := s.formattedImages(ctx, ids[:middle], format)
	if err != nil {
		return nil, err
	}

	right, err := s.formattedImages(ctx, ids[middle:], format)
	if err != nil {
		return nil, err
	}

	maps.Copy(left, right)

	return left, nil
}

func (s *Extractor) extract(
	ctx context.Context,
	row *schema.UsersRow,
	fields *pb.UserFields,
	currentUserID int64,
	currentUserRoles []string,
	data userExtractionData,
) (*pb.User, error) {
	identity := ""
	if row.Identity != nil {
		identity = *row.Identity
	}

	user := &pb.User{
		Id:       row.ID,
		Deleted:  row.Deleted,
		Route:    frontend.UserRoute(row.ID, row.Identity),
		Identity: identity,
	}

	isMe := row.ID == currentUserID

	if isMe {
		user.TermsAcceptanceRequired = row.TermsVersion == nil || *row.TermsVersion < users.TermsVersion
		user.ContactsPublic = row.ContactsPublic
		user.ContactsRevision = row.ContactsRevision
	}

	if !row.Deleted || util.Contains(currentUserRoles, users.RoleAdmin) {
		if err := setUserProfile(row, fields, user); err != nil {
			return nil, err
		}

		setUserImages(row, fields, data, user)

		setVisibleUserFields(row, fields, currentUserID, currentUserRoles, data, user, isMe)
	}

	if isMe {
		if err := s.setOwnUserFields(ctx, row, fields, user); err != nil {
			return nil, err
		}
	}

	return user, nil
}

func (s *Extractor) setOwnUserFields(
	ctx context.Context,
	row *schema.UsersRow,
	fields *pb.UserFields,
	user *pb.User,
) error {
	if fields.GetVotesLeft() {
		user.VotesLeft = row.VotesLeft
	}

	if fields.GetVotesPerDay() {
		user.VotesPerDay = row.VotesPerDay
	}

	if fields.GetLanguage() {
		user.Language = row.Language
	}

	if fields.GetTimezone() {
		user.Timezone = row.Timezone
	}

	if fields.GetImg() && row.Img != nil {
		img, err := s.imageStorage.Image(ctx, *row.Img)
		if errors.Is(err, storage.ErrImageNotFound) {
			logging.Warnf("user %d references missing image %d, skipping img: %v", row.ID, *row.Img, err)
		} else if err != nil {
			return fmt.Errorf("load user image: %w", err)
		}

		user.Img = imagemapper.FromStorage(img)
	}

	return nil
}

func setVisibleUserFields(
	row *schema.UsersRow,
	fields *pb.UserFields,
	currentUserID int64,
	currentUserRoles []string,
	data userExtractionData,
	user *pb.User,
	isMe bool,
) {
	if fields.GetEmail() && row.EMail != nil &&
		(isMe || util.Contains(currentUserRoles, users.RoleModer)) {
		user.Email = *row.EMail
	}

	if fields.GetPicturesAcceptedCount() {
		user.PicturesAcceptedCount = data.counts[row.ID]
	}

	if fields.GetLastIp() && util.Contains(currentUserRoles, users.RoleModer) &&
		row.LastIP.IsValid() {
		user.LastIp = row.LastIP.Addr().Unmap().String()
	}

	if fields.GetLogin() && row.Login != nil && util.Contains(currentUserRoles, users.RoleModer) {
		user.Login = *row.Login
	}

	// Contacts go to anonymous visitors only when the owner opted in; any signed-in user
	// (moderators included) always sees them.
	if fields.GetContacts() && (row.ContactsPublic || currentUserID != 0) {
		user.Contacts = make([]*pb.UserContact, 0, len(row.Contacts))
		for _, contact := range row.Contacts {
			user.Contacts = append(user.Contacts, &pb.UserContact{
				Platform: pb.UserContactPlatform(contact.Platform),
				Username: contact.Username,
			})
		}
	}
}

func setUserImages(row *schema.UsersRow, fields *pb.UserFields, data userExtractionData, user *pb.User) {
	if row.Img != nil {
		if avatar, ok := data.avatars[*row.Img]; ok {
			user.Avatar = imagemapper.FromStorage(&avatar)
		} else {
			logging.Warnf("user %d references missing image %d, skipping avatar", row.ID, *row.Img)
		}

		if user.GetAvatar() != nil && fields.GetPhoto() {
			if photo, ok := data.photos[*row.Img]; ok {
				user.Photo = imagemapper.FromStorage(&photo)
			} else {
				logging.Warnf("user %d references missing image %d, skipping photo", row.ID, *row.Img)
			}
		}
	}
}

func setUserProfile(row *schema.UsersRow, fields *pb.UserFields, user *pb.User) error {
	longAway := true

	if row.LastOnline != nil {
		date := time.Now().AddDate(0, -6, 0)
		longAway = date.After(*row.LastOnline)
	}

	user.Name = row.Name
	user.LongAway = longAway
	user.Green = row.Green
	user.SpecsWeight = row.SpecsWeight

	count, err := util.Count32(row.PicturesAdded)
	if err != nil {
		return fmt.Errorf("convert picture count: %w", err)
	}

	user.PicturesAdded = count

	if fields.GetRegDate() && row.RegDate != nil {
		user.CreateTime = timestamppb.New(*row.RegDate)
	}

	if row.LastOnline != nil {
		user.LastOnline = timestamppb.New(*row.LastOnline)
	}

	if row.EMail != nil {
		gr := gravatar.New(*row.EMail)
		user.Gravatar = gr.Size(avatarSize).Rating(gravatar.G).AvatarURL()

		if fields.GetGravatarLarge() {
			user.GravatarLarge = gr.Size(avatarLargeSize).Rating(gravatar.G).AvatarURL()
		}
	}

	return nil
}
