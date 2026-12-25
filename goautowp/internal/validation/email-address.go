package validation

import (
	"regexp"
	"strings"
)

const (
	maxEmailLength      = 254
	maxEmailLocalLength = 64
	emailAtom           = "[a-zA-Z0-9!#$%&'*+/=?^_`{|}~-]+"
	emailLabel          = "[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?"
)

// Match Angular's email validator for a single mailbox in a contact field.
var mailboxPattern = regexp.MustCompile(
	"^" + emailAtom + "(?:\\." + emailAtom + ")*@" + emailLabel + "(?:\\." + emailLabel + ")*$",
)

// EmailAddress validator.
type EmailAddress struct{}

// IsValidString IsValidString.
func (s *EmailAddress) IsValidString(value string) ([]string, error) {
	local, _, _ := strings.Cut(value, "@")
	if len(value) > maxEmailLength || len(local) > maxEmailLocalLength || !mailboxPattern.MatchString(value) {
		return []string{EmailAddressInvalidFormat}, nil
	}

	return []string{}, nil
}

// IsValidInt32 IsValidInt32.
func (s *EmailAddress) IsValidInt32(int32) ([]string, error) {
	return []string{EmailAddressInvalidFormat}, nil
}
