// Package objection validates the common fields of manual and author suppression requests.
package objection

import (
	"fmt"
	"strings"

	"github.com/autowp/goautowp/internal/compliance"
	"github.com/autowp/goautowp/internal/validation"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

type Request interface {
	GetReference() string
	GetNote() string
	GetContactEmail() string
	GetSourceText() string
}

func Options(in Request, authorID int64) (compliance.CreateOptions, []*errdetails.BadRequest_FieldViolation, error) {
	const (
		referenceLimit = 255
		emailLimit     = 255
		noteLimit      = 4000
	)

	opts := compliance.CreateOptions{AuthorUserID: authorID, SourceText: in.GetSourceText()}

	var violations []*errdetails.BadRequest_FieldViolation

	for _, field := range []struct {
		name     string
		raw      string
		dest     *string
		limit    int
		required bool
	}{
		{"reference", in.GetReference(), &opts.Reference, referenceLimit, true},
		{"contact_email", in.GetContactEmail(), &opts.ContactEmail, emailLimit, false},
		{"note", in.GetNote(), &opts.Note, noteLimit, false},
	} {
		filter := validation.InputFilter{
			Filters:    []validation.FilterInterface{&validation.StringTrimFilter{}},
			Validators: []validation.ValidatorInterface{&validation.StringLength{Max: field.limit}},
		}
		if field.required {
			filter.Validators = append(filter.Validators, &validation.NotEmpty{})
		}

		if field.name == "contact_email" && strings.TrimSpace(field.raw) != "" {
			filter.Validators = append(filter.Validators, &validation.EmailAddress{})
		}

		value, problems, err := filter.IsValidString(field.raw)
		if err != nil {
			return opts, nil, fmt.Errorf("validate %s: %w", field.name, err)
		}

		*field.dest = value
		for _, problem := range problems {
			violations = append(
				violations,
				&errdetails.BadRequest_FieldViolation{Field: field.name, Description: problem},
			)
		}
	}

	return opts, violations, nil
}
