package items

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"github.com/autowp/goautowp/internal/validation"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const (
	fullNameField               = "full_name"
	bodyField                   = "body"
	beginYearField              = "begin_year"
	beginMonthField             = "begin_month"
	endYearField                = "end_year"
	endMonthField               = "end_month"
	beginModelYearField         = "begin_model_year"
	endModelYearField           = "end_model_year"
	beginModelYearFractionField = "begin_model_year_fraction"
	endModelYearFractionField   = "end_model_year_fraction"
	isConceptField              = "is_concept"
	isConceptInheritField       = "is_concept_inherit"
	producedField               = "produced"
	producedExactlyField        = "produced_exactly"
	specIDField                 = "spec_id"
	locationField               = "location"
	nameField                   = "name"
	catnameField                = "catname"
	engineItemIDField           = "engine_item_id"
	engineInheritField          = "engine_inherit"
)

type itemValidation struct {
	item              *pb.Item
	maskPaths         []string
	repository        *items.Repository
	isVehicleOrEngine bool
	violations        []*errdetails.BadRequest_FieldViolation
}

func validateItem(
	ctx context.Context,
	item *pb.Item,
	repository *items.Repository,
	maskPaths, roles []string,
) ([]*errdetails.BadRequest_FieldViolation, error) {
	check := itemValidation{
		item:       item,
		maskPaths:  maskPaths,
		repository: repository,
		isVehicleOrEngine: item.GetItemTypeId() == pb.ItemType_ITEM_TYPE_VEHICLE ||
			item.GetItemTypeId() == pb.ItemType_ITEM_TYPE_ENGINE,
		violations: make([]*errdetails.BadRequest_FieldViolation, 0),
	}
	if err := check.validateTypeAndEngine(ctx, roles); err != nil {
		return nil, err
	}

	check.validateDependentFields()

	if err := check.validateNames(ctx); err != nil {
		return nil, err
	}

	if err := check.validateBodyAndSpec(ctx); err != nil {
		return nil, err
	}

	if err := check.validateModelYears(); err != nil {
		return nil, err
	}

	if err := check.validateProduction(); err != nil {
		return nil, err
	}

	return check.violations, nil
}

func (v *itemValidation) includes(field string) bool {
	return v.maskPaths == nil || util.Contains(v.maskPaths, field)
}

func (v *itemValidation) add(field string, descriptions ...string) {
	for _, description := range descriptions {
		v.violations = append(
			v.violations,
			&errdetails.BadRequest_FieldViolation{Field: field, Description: description},
		)
	}
}

func (v *itemValidation) validateTypeAndEngine(ctx context.Context, roles []string) error {
	item := v.item
	if v.includes("is_group") {
		switch item.GetItemTypeId() {
		case pb.ItemType_ITEM_TYPE_VEHICLE, pb.ItemType_ITEM_TYPE_ENGINE, pb.ItemType_ITEM_TYPE_UNKNOWN:
			if item.GetId() > 0 {
				_, err := v.repository.ItemParent(ctx, &query.ItemParentListOptions{
					ParentID: item.GetId(),
				}, items.ItemParentFields{})
				if err != nil && !errors.Is(err, items.ErrItemNotFound) {
					return err
				}

				if err == nil {
					item.IsGroup = true
				}
			}

		case pb.ItemType_ITEM_TYPE_CATEGORY,
			pb.ItemType_ITEM_TYPE_TWINS,
			pb.ItemType_ITEM_TYPE_BRAND,
			pb.ItemType_ITEM_TYPE_FACTORY,
			pb.ItemType_ITEM_TYPE_MUSEUM,
			pb.ItemType_ITEM_TYPE_PERSON,
			pb.ItemType_ITEM_TYPE_COPYRIGHT:
			item.IsGroup = true
		}
	}

	switch item.GetItemTypeId() {
	case pb.ItemType_ITEM_TYPE_VEHICLE,
		pb.ItemType_ITEM_TYPE_ENGINE,
		pb.ItemType_ITEM_TYPE_CATEGORY,
		pb.ItemType_ITEM_TYPE_TWINS,
		pb.ItemType_ITEM_TYPE_BRAND,
		pb.ItemType_ITEM_TYPE_FACTORY,
		pb.ItemType_ITEM_TYPE_MUSEUM,
		pb.ItemType_ITEM_TYPE_PERSON,
		pb.ItemType_ITEM_TYPE_COPYRIGHT:
	case pb.ItemType_ITEM_TYPE_UNKNOWN:
		fallthrough
	default:
		v.add("item_type_id", "unexpected `item_type_id`")
	}

	canEditEngine := util.Contains(roles, users.RoleCarsModer)

	if v.includes(engineInheritField) {
		if item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_VEHICLE {
			if item.GetId() > 0 || item.GetEngineInherit() {
				v.add(engineInheritField, "engine_inherit can be used only for vehicle")
			}
		} else {
			changesRestrictedEngineInherit := item.GetId() > 0 || (item.GetId() == 0 && item.GetEngineInherit())
			if changesRestrictedEngineInherit && !canEditEngine {
				v.add(engineInheritField, grpcerrors.PermissionDeniedMessage)
			}
		}
	}

	if v.includes(engineItemIDField) {
		changesRestrictedEngineItemID := item.GetId() > 0 || (item.GetId() == 0 && item.GetEngineItemId() > 0)

		switch {
		case item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_VEHICLE:
			if item.GetId() > 0 || item.GetEngineItemId() > 0 {
				v.add(engineItemIDField, "engine_item_id can be used only for vehicle")
			}
		case changesRestrictedEngineItemID && !canEditEngine:
			v.add(engineItemIDField, grpcerrors.PermissionDeniedMessage)
		default:
			if item.GetEngineItemId() > 0 {
				_, err := v.repository.Item(ctx, &query.ItemListOptions{
					ItemID: item.GetEngineItemId(),
					TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDEngine},
				}, nil)
				if err != nil && !errors.Is(err, items.ErrItemNotFound) {
					return err
				}

				if err != nil {
					v.add(engineItemIDField, err.Error())
				}
			}
		}
	}

	return nil
}

func (v *itemValidation) validateDependentFields() {
	item := v.item
	touchesToday := v.includes("today")
	endYearInPast := item.GetEndYear() > 0 && int(item.GetEndYear()) < time.Now().Year()

	if touchesToday && endYearInPast {
		item.Today = &wrapperspb.BoolValue{Value: false}
	}

	touchesSpecID := v.includes(specIDField)
	if touchesSpecID && item.GetSpecId() > 0 && item.GetSpecInherit() {
		item.SpecId = 0
	}

	touchesLocation := v.includes(locationField)
	isLocationlessType := !util.Contains(
		[]pb.ItemType{pb.ItemType_ITEM_TYPE_FACTORY, pb.ItemType_ITEM_TYPE_MUSEUM},
		item.GetItemTypeId(),
	)

	if touchesLocation && isLocationlessType {
		if item.GetLocation() != nil {
			v.add(locationField, "location can be used only for factory or museum")
		}
	}

	touchesFullName := v.includes(fullNameField)
	if touchesFullName &&
		item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_BRAND && len(item.GetFullName()) > 0 {
		v.add(fullNameField, "full_name can be used only for brand")
	}

	if !v.isVehicleOrEngine {
		if v.includes(isConceptField) && item.GetIsConcept() {
			v.add(isConceptField, "is_concept can be used only for vehicle or engine")
		}

		if v.includes(isConceptInheritField) &&
			item.GetIsConceptInherit() {
			v.add(isConceptInheritField, "is_concept_inherit can be used only for vehicle or engine")
		}

		if v.includes(producedField) && item.GetProduced() != nil {
			v.add(producedField, "produced can be used only for vehicle or engine")
		}

		if v.includes(producedExactlyField) &&
			item.GetProducedExactly() {
			v.add(producedExactlyField, "produced_exactly can be used only for vehicle or engine")
		}
	}
}

func (v *itemValidation) validateNames(ctx context.Context) error {
	item := v.item

	var (
		problems []string
		err      error
	)

	if v.includes(nameField) {
		nameInputFilter := validation.InputFilter{
			Filters: []validation.FilterInterface{
				&validation.StringTrimFilter{},
				&validation.StringSingleSpaces{},
			},
			Validators: []validation.ValidatorInterface{
				&validation.StringLength{
					Min: schema.ItemNameMinLength,
					Max: schema.ItemNameMaxLength,
				},
			},
		}

		item.Name, problems, err = nameInputFilter.IsValidString(item.GetName())
		if err != nil {
			return err
		}

		v.add(nameField, problems...)
	}

	if v.includes(fullNameField) {
		fullNameInputFilter := validation.InputFilter{
			Filters: []validation.FilterInterface{
				&validation.StringTrimFilter{},
				&validation.StringSingleSpaces{},
			},
			Validators: []validation.ValidatorInterface{
				&validation.StringLength{Max: schema.ItemFullNameMaxLength},
			},
		}

		item.FullName, problems, err = fullNameInputFilter.IsValidString(item.GetFullName())
		if err != nil {
			return err
		}

		v.add(fullNameField, problems...)
	}

	if item.GetItemTypeId() == pb.ItemType_ITEM_TYPE_VEHICLE {
		if item.GetEngineItemId() > 0 &&
			v.includes(engineItemIDField) {
			exists, err := v.repository.Exists(ctx, query.ItemListOptions{
				ItemID: item.GetEngineItemId(),
				TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDEngine},
			})
			if err != nil {
				return err
			}

			if !exists {
				v.add(engineItemIDField, fmt.Sprintf("engine `%d` not found", item.GetEngineItemId()))
			}
		}
	} else {
		if item.GetEngineItemId() > 0 && v.includes(engineItemIDField) {
			v.add(engineItemIDField, "engine_item_id can be used only for vehicle")
		}

		if item.GetEngineInherit() && v.includes(engineInheritField) {
			v.add(engineInheritField, "engine_inherit can be used only for vehicle")
		}
	}

	if v.includes(catnameField) {
		if util.Contains(
			[]pb.ItemType{pb.ItemType_ITEM_TYPE_CATEGORY, pb.ItemType_ITEM_TYPE_BRAND},
			item.GetItemTypeId(),
		) {
			catnameInputFilter := validation.InputFilter{
				Filters: []validation.FilterInterface{
					&validation.StringTrimFilter{},
					&validation.StringSingleSpaces{},
					&validation.StringSanitizeFilename{},
				},
				Validators: []validation.ValidatorInterface{
					&validation.StringLength{
						Min: schema.ItemCatnameMinLength,
						Max: schema.ItemCatnameMaxLength,
					},
				},
			}

			item.Catname, problems, err = catnameInputFilter.IsValidString(item.GetCatname())
			if err != nil {
				return err
			}

			v.add(catnameField, problems...)

			if len(problems) == 0 {
				exists, err := v.repository.Exists(
					ctx,
					query.ItemListOptions{Catname: item.GetCatname(), ExcludeID: item.GetId()},
				)
				if err != nil {
					return err
				}

				if exists {
					v.add(catnameField, fmt.Sprintf("`%s` already exists", item.GetCatname()))
				}
			}
		} else if len(item.GetCatname()) > 0 {
			v.add(catnameField, "catname can be used only for brand or category")
		}
	}

	return nil
}

func (v *itemValidation) validateBodyAndSpec(ctx context.Context) error {
	item := v.item

	var (
		problems []string
		err      error
	)

	if v.includes(bodyField) {
		if v.isVehicleOrEngine {
			bodyInputFilter := validation.InputFilter{
				Filters: []validation.FilterInterface{
					&validation.StringTrimFilter{},
					&validation.StringSingleSpaces{},
				},
				Validators: []validation.ValidatorInterface{
					&validation.StringLength{
						Min: schema.ItemBodyMinLength,
						Max: schema.ItemBodyMaxLength,
					},
				},
			}

			item.Body, problems, err = bodyInputFilter.IsValidString(item.GetBody())
			if err != nil {
				return err
			}

			v.add(bodyField, problems...)
		} else if len(item.GetBody()) > 0 {
			v.add(bodyField, "body can be used only with vehicle or engine")
		}
	}

	if v.includes(specIDField) {
		if v.isVehicleOrEngine {
			if item.GetSpecId() != 0 {
				exists, err := v.repository.SpecExists(ctx, item.GetSpecId())
				if err != nil {
					return err
				}

				if !exists {
					v.add(specIDField, fmt.Sprintf("spec `%d` not found", item.GetSpecId()))
				}
			}
		} else {
			if item.GetSpecId() > 0 {
				v.add(specIDField, "spec_id can be used only with vehicle or engine")
			}

			if item.GetSpecInherit() {
				v.add("spec_inherit", "spec_inherit can be used only with vehicle or engine")
			}
		}
	}

	return nil
}

func (v *itemValidation) validateModelYears() error {
	item := v.item

	var (
		problems []string
		err      error
	)

	if v.includes(beginModelYearField) {
		if v.isVehicleOrEngine {
			if item.GetBeginModelYear() > 0 {
				var maxYear int32 = schema.ItemYearMax

				if item.GetEndModelYear() > 0 {
					maxYear = item.GetEndModelYear()
				}

				beginModelYearInputFilter := validation.InputFilter{
					Validators: []validation.ValidatorInterface{
						&validation.Between{Min: schema.ItemYearMin, Max: maxYear},
					},
				}

				item.BeginModelYear, problems, err = beginModelYearInputFilter.IsValidInt32(
					item.GetBeginModelYear(),
				)
				if err != nil {
					return err
				}

				v.add(beginModelYearField, problems...)
			}
		} else if item.GetBeginModelYear() > 0 {
			v.add(beginModelYearField, "begin_model_year can be used only with vehicle or engine")
		}
	}

	if v.includes(beginModelYearFractionField) {
		if v.isVehicleOrEngine {
			if len(item.GetBeginModelYearFraction()) > 0 {
				beginModelYearFractionInputFilter := validation.InputFilter{
					Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
					Validators: []validation.ValidatorInterface{
						&validation.InArray{HaystackString: []string{"¼", "½", "¾"}},
					},
				}

				item.BeginModelYearFraction, problems, err = beginModelYearFractionInputFilter.IsValidString(
					item.GetBeginModelYearFraction(),
				)
				if err != nil {
					return err
				}

				v.add(beginModelYearFractionField, problems...)
			}
		} else if len(item.GetBeginModelYearFraction()) > 0 {
			v.add(beginModelYearFractionField, "begin_model_year_fraction can be used only with vehicle or engine")
		}
	}

	if v.includes(endModelYearField) {
		if v.isVehicleOrEngine {
			if item.GetEndModelYear() > 0 {
				var minYear int32 = schema.ItemYearMin

				if item.GetBeginModelYear() > 0 {
					minYear = item.GetBeginModelYear()
				}

				endModelYearInputFilter := validation.InputFilter{
					Validators: []validation.ValidatorInterface{
						&validation.Between{Min: minYear, Max: schema.ItemYearMax},
					},
				}

				item.EndModelYear, problems, err = endModelYearInputFilter.IsValidInt32(
					item.GetEndModelYear(),
				)
				if err != nil {
					return err
				}

				v.add(endModelYearField, problems...)
			}
		} else if item.GetEndModelYear() > 0 {
			v.add(endModelYearField, "end_model_year can be used only with vehicle or engine")
		}
	}

	if v.includes(endModelYearFractionField) {
		if v.isVehicleOrEngine {
			if len(item.GetEndModelYearFraction()) > 0 {
				endModelYearFractionInputFilter := validation.InputFilter{
					Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
					Validators: []validation.ValidatorInterface{
						&validation.InArray{HaystackString: []string{"¼", "½", "¾"}},
					},
				}

				item.EndModelYearFraction, problems, err = endModelYearFractionInputFilter.IsValidString(
					item.GetEndModelYearFraction(),
				)
				if err != nil {
					return err
				}

				v.add(endModelYearFractionField, problems...)
			}
		} else if len(item.GetEndModelYearFraction()) > 0 {
			v.add(endModelYearFractionField, "end_model_year_fraction can be used only with vehicle or engine")
		}
	}

	return nil
}

func (v *itemValidation) validateProduction() error {
	item := v.item

	var (
		problems []string
		err      error
	)

	if v.includes(beginYearField) && item.GetBeginYear() > 0 {
		var maxYear int32 = schema.ItemYearMax

		if item.GetEndYear() > 0 {
			maxYear = item.GetEndYear()
		}

		beginYearInputFilter := validation.InputFilter{
			Validators: []validation.ValidatorInterface{
				&validation.Between{Min: schema.ItemYearMin, Max: maxYear},
			},
		}

		item.BeginYear, problems, err = beginYearInputFilter.IsValidInt32(item.GetBeginYear())
		if err != nil {
			return err
		}

		v.add(beginYearField, problems...)
	}

	if v.includes(beginMonthField) && item.GetBeginMonth() > 0 {
		beginMonthInputFilter := validation.InputFilter{
			Validators: []validation.ValidatorInterface{
				&validation.Between{Min: int32(time.January), Max: int32(time.December)},
			},
		}

		item.BeginMonth, problems, err = beginMonthInputFilter.IsValidInt32(item.GetBeginMonth())
		if err != nil {
			return err
		}

		v.add(beginMonthField, problems...)
	}

	if v.includes(endYearField) && item.GetEndYear() > 0 {
		var minYear int32 = schema.ItemYearMin

		if item.GetBeginYear() > 0 {
			minYear = item.GetBeginYear()
		}

		endYearInputFilter := validation.InputFilter{
			Validators: []validation.ValidatorInterface{
				&validation.Between{Min: minYear, Max: schema.ItemYearMax},
			},
		}

		item.EndYear, problems, err = endYearInputFilter.IsValidInt32(item.GetEndYear())
		if err != nil {
			return err
		}

		v.add(endYearField, problems...)
	}

	if v.includes(endMonthField) && item.GetEndMonth() > 0 {
		endMonthInputFilter := validation.InputFilter{
			Validators: []validation.ValidatorInterface{
				&validation.Between{Min: int32(time.January), Max: int32(time.December)},
			},
		}

		item.EndMonth, problems, err = endMonthInputFilter.IsValidInt32(item.GetEndMonth())
		if err != nil {
			return err
		}

		v.add(endMonthField, problems...)
	}

	if v.includes(producedField) && item.GetProduced() != nil {
		producedInputFilter := validation.InputFilter{
			Validators: []validation.ValidatorInterface{
				&validation.Between{Min: 0, Max: math.MaxInt32},
			},
		}

		var produced int32

		produced, problems, err = producedInputFilter.IsValidInt32(item.GetProduced().GetValue())
		if err != nil {
			return err
		}

		item.GetProduced().Value = produced

		v.add(producedField, problems...)
	}

	return nil
}
