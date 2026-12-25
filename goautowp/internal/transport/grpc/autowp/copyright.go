package autowp

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/validation"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
)

func copyrightMessage(notice *pb.CopyrightNotice) (string, []*errdetails.BadRequest_FieldViolation) {
	name, email := strings.TrimSpace(notice.GetName()), strings.TrimSpace(notice.GetEmail())
	material, details := strings.TrimSpace(notice.GetMaterial()), strings.TrimSpace(notice.GetDetails())

	var fields []*errdetails.BadRequest_FieldViolation

	check := func(valid bool, field string) {
		if !valid {
			fields = append(fields, &errdetails.BadRequest_FieldViolation{Field: field, Description: "Invalid value"})
		}
	}

	const contactLimit = 255

	emailProblems, _ := (&validation.EmailAddress{}).IsValidString(email)

	check(name != "" && utf8.RuneCountInString(name) <= contactLimit, "name")
	check(len(emailProblems) == 0 && utf8.RuneCountInString(email) <= contactLimit, "email")
	check(details != "", "message")
	check(notice.GetAccurate(), "accurate")

	if notice.GetAppeal() {
		check(material != "" && utf8.RuneCountInString(material) <= contentReportMessageMaxLength, "url")

		return strings.Join([]string{
			"[Takedown appeal submitted via /copyright]",
			"Material URL/identifier: " + material,
			"Reason the removal was a mistake: " + details,
			"Submitted by: " + name + " <" + email + ">",
			"Accuracy statement: confirmed",
		}, "\n"), fields
	}

	urlProblems, _ := (&validation.URL{}).IsValidString(material)
	check(len(urlProblems) == 0, "url")
	check(notice.GetGoodFaith(), "good_faith")
	check(notice.GetCapacity() == "agent" || notice.GetCapacity() == "rights-holder", "capacity")
	check(slices.Contains([]string{"copyright", "privacy", "trademark", "other"}, notice.GetKind()), "reason")

	return strings.Join([]string{
		"[Copyright/content notice submitted via /copyright]",
		"Type: " + notice.GetKind(),
		"Material URL: " + material,
		"Identification of the work / right: " + details,
		"Submitted by: " + name + " <" + email + ">",
		"Capacity: " + notice.GetCapacity(),
		"Good-faith statement: confirmed",
		"Accuracy statement: confirmed",
	}, "\n"), fields
}
