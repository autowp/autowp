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
	nameField          = "name"
	catnameField       = "catname"
	engineItemIDField  = "engine_item_id"
	engineInheritField = "engine_inherit"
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

	touchesSpecID := v.includes("spec_id")
	if touchesSpecID && item.GetSpecId() > 0 && item.GetSpecInherit() {
		item.SpecId = 0
	}

	touchesLocation := v.includes("location")
	isLocationlessType := !util.Contains(
		[]pb.ItemType{pb.ItemType_ITEM_TYPE_FACTORY, pb.ItemType_ITEM_TYPE_MUSEUM},
		item.GetItemTypeId(),
	)

	if touchesLocation && isLocationlessType {
		if item.GetLocation() != nil {
			v.add("location", "location can be used only for factory or museum")
		}
	}

	touchesFullName := v.includes("full_name")
	if touchesFullName &&
		item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_BRAND && len(item.GetFullName()) > 0 {
		v.add("full_name", "full_name can be used only for brand")
	}

	if !v.isVehicleOrEngine {
		if v.includes("is_concept") && item.GetIsConcept() {
			v.add("is_concept", "is_concept can be used only for vehicle or engine")
		}

		if v.includes("is_concept_inherit") &&
			item.GetIsConceptInherit() {
			v.add("is_concept_inherit", "is_concept_inherit can be used only for vehicle or engine")
		}

		if v.includes("produced") && item.GetProduced() != nil {
			v.add("produced", "produced can be used only for vehicle or engine")
		}

		if v.includes("produced_exactly") &&
			item.GetProducedExactly() {
			v.add("produced_exactly", "produced_exactly can be used only for vehicle or engine")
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

	if v.includes("full_name") {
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

		v.add("full_name", problems...)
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

	if v.includes("body") {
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

			v.add("body", problems...)
		} else if len(item.GetBody()) > 0 {
			v.add("body", "body can be used only with vehicle or engine")
		}
	}

	if v.includes("spec_id") {
		if v.isVehicleOrEngine {
			if item.GetSpecId() != 0 {
				exists, err := v.repository.SpecExists(ctx, item.GetSpecId())
				if err != nil {
					return err
				}

				if !exists {
					v.add("spec_id", fmt.Sprintf("spec `%d` not found", item.GetSpecId()))
				}
			}
		} else {
			if item.GetSpecId() > 0 {
				v.add("spec_id", "spec_id can be used only with vehicle or engine")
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

	if v.includes("begin_model_year") {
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

				v.add("begin_model_year", problems...)
			}
		} else if item.GetBeginModelYear() > 0 {
			v.add("begin_model_year", "begin_model_year can be used only with vehicle or engine")
		}
	}

	if v.includes("begin_model_year_fraction") {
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

				v.add("begin_model_year_fraction", problems...)
			}
		} else if len(item.GetBeginModelYearFraction()) > 0 {
			v.add("begin_model_year_fraction", "begin_model_year_fraction can be used only with vehicle or engine")
		}
	}

	if v.includes("end_model_year") {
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

				v.add("end_model_year", problems...)
			}
		} else if item.GetEndModelYear() > 0 {
			v.add("end_model_year", "end_model_year can be used only with vehicle or engine")
		}
	}

	if v.includes("end_model_year_fraction") {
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

				v.add("end_model_year_fraction", problems...)
			}
		} else if len(item.GetEndModelYearFraction()) > 0 {
			v.add("end_model_year_fraction", "end_model_year_fraction can be used only with vehicle or engine")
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

	if v.includes("begin_year") && item.GetBeginYear() > 0 {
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

		v.add("begin_year", problems...)
	}

	if v.includes("begin_month") && item.GetBeginMonth() > 0 {
		beginMonthInputFilter := validation.InputFilter{
			Validators: []validation.ValidatorInterface{
				&validation.Between{Min: int32(time.January), Max: int32(time.December)},
			},
		}

		item.BeginMonth, problems, err = beginMonthInputFilter.IsValidInt32(item.GetBeginMonth())
		if err != nil {
			return err
		}

		v.add("begin_month", problems...)
	}

	if v.includes("end_year") && item.GetEndYear() > 0 {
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

		v.add("end_year", problems...)
	}

	if v.includes("end_month") && item.GetEndMonth() > 0 {
		endMonthInputFilter := validation.InputFilter{
			Validators: []validation.ValidatorInterface{
				&validation.Between{Min: int32(time.January), Max: int32(time.December)},
			},
		}

		item.EndMonth, problems, err = endMonthInputFilter.IsValidInt32(item.GetEndMonth())
		if err != nil {
			return err
		}

		v.add("end_month", problems...)
	}

	if v.includes("produced") && item.GetProduced() != nil {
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

		v.add("produced", problems...)
	}

	return nil
}
