package validation

import (
	"errors"

	"github.com/dpapathanasiou/go-recaptcha"
)

const recaptchaInvalid = "Invalid captcha"

var errRecaptchaUnavailable = errors.New("captcha verification unavailable")

// Recaptcha checks a response token for the submitting client.
type Recaptcha struct {
	ClientIP string
	confirm  func(string, string) (bool, error)
}

func (s *Recaptcha) IsValidString(value string) ([]string, error) {
	if value == "" {
		return []string{NotEmptyIsEmpty}, nil
	}

	confirm := s.confirm
	if confirm == nil {
		confirm = recaptcha.Confirm
	}

	verified, err := confirm(s.ClientIP, value)
	if err != nil {
		// Both gRPC handlers forward the error message to the client.
		return nil, errRecaptchaUnavailable
	}

	if !verified {
		return []string{recaptchaInvalid}, nil
	}

	return nil, nil
}

func (s *Recaptcha) IsValidInt32(int32) ([]string, error) {
	return []string{recaptchaInvalid}, nil
}
