package users

import (
	"errors"
	"fmt"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/config"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/timezones"
	"github.com/autowp/goautowp/internal/usercontacts"
	"github.com/autowp/goautowp/internal/util"
	"github.com/autowp/goautowp/internal/validation"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

const (
	languageField = "language"
	timezoneField = "timezone"
)

// contactErrorText maps a usercontacts.Parse error to a short user-facing description. The
// Angular form gives localised instant feedback from its own mirror of the registry; this text
// is the rare server-side fallback and follows the existing convention of English descriptions.
func contactErrorText(err error) string {
	switch {
	case errors.Is(err, usercontacts.ErrWrongPlatform):
		return "This link belongs to a different platform"
	case errors.Is(err, usercontacts.ErrNotAProfile):
		return "This link is not a profile page"
	case errors.Is(err, usercontacts.ErrTooLong):
		return "This is too long"
	case errors.Is(err, usercontacts.ErrUnknownPlatform):
		return "Unknown platform"
	default:
		return "This does not look like a valid username or profile link"
	}
}

func validateUser(
	user *pb.User,
	languages map[string]config.LanguageConfig,
	maskPaths []string,
) ([]*errdetails.BadRequest_FieldViolation, error) {
	var (
		result   = make([]*errdetails.BadRequest_FieldViolation, 0)
		problems []string
		err      error
	)

	if util.Contains(maskPaths, languageField) {
		langs := make([]string, 0, len(languages))
		for lang := range languages {
			langs = append(langs, lang)
		}

		languageInputFilter := validation.InputFilter{
			Filters: []validation.FilterInterface{
				&validation.StringTrimFilter{},
				&validation.StringSingleSpaces{},
			},
			Validators: []validation.ValidatorInterface{
				&validation.InArray{HaystackString: langs},
			},
		}

		user.Language, problems, err = languageInputFilter.IsValidString(user.GetLanguage())
		if err != nil {
			return nil, fmt.Errorf("users.validateUser: IsValidString: %w", err)
		}

		for _, fv := range problems {
			result = append(result, &errdetails.BadRequest_FieldViolation{
				Field:       languageField,
				Description: fv,
			})
		}
	}

	if util.Contains(maskPaths, timezoneField) {
		timezoneInputFilter := validation.InputFilter{
			Filters: []validation.FilterInterface{
				&validation.StringTrimFilter{},
				&validation.StringSingleSpaces{},
			},
			Validators: []validation.ValidatorInterface{
				&validation.InArray{HaystackString: timezones.List()},
			},
		}

		user.Timezone, problems, err = timezoneInputFilter.IsValidString(user.GetTimezone())
		if err != nil {
			return nil, fmt.Errorf("users.validateUser: IsValidString: %w", err)
		}

		for _, fv := range problems {
			result = append(result, &errdetails.BadRequest_FieldViolation{
				Field:       timezoneField,
				Description: fv,
			})
		}
	}

	return result, nil
}

func parseContacts(
	userID int64,
	contacts []*pb.UserContact,
) ([]schema.UserContactRow, []*errdetails.BadRequest_FieldViolation) {
	var result []*errdetails.BadRequest_FieldViolation

	rows := make([]schema.UserContactRow, 0, len(contacts))
	seen := make(map[pb.UserContactPlatform]bool)

	for i, contact := range contacts {
		field := fmt.Sprintf("contacts[%d]", i)
		platform := contact.GetPlatform()

		if platform == pb.UserContactPlatform_USER_CONTACT_PLATFORM_UNSPECIFIED {
			if contact.GetUsername() != "" {
				result = append(result, &errdetails.BadRequest_FieldViolation{
					Field:       field,
					Description: "Select a platform",
				})
			}

			continue
		}

		if platform < pb.UserContactPlatform_USER_CONTACT_PLATFORM_DRIVE2 ||
			platform > pb.UserContactPlatform_USER_CONTACT_PLATFORM_VK {
			result = append(
				result,
				&errdetails.BadRequest_FieldViolation{
					Field:       field,
					Description: contactErrorText(usercontacts.ErrUnknownPlatform),
				},
			)

			continue
		}

		platformID := schema.UserContactPlatform(platform)

		username, err := usercontacts.Parse(platformID, contact.GetUsername())
		if err != nil {
			result = append(result, &errdetails.BadRequest_FieldViolation{
				Field:       field,
				Description: contactErrorText(err),
			})

			continue
		}

		if username == "" {
			continue // blank row — dropped on save
		}

		if seen[platform] {
			result = append(result, &errdetails.BadRequest_FieldViolation{
				Field:       field,
				Description: "This platform is already listed",
			})

			continue
		}

		seen[platform] = true

		rows = append(rows, schema.UserContactRow{UserID: userID, Platform: platformID, Username: username})
	}

	return rows, result
}
