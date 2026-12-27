package items

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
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
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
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
	if err := v.validateGroup(ctx); err != nil {
		return err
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

	v.validateEngineInheritance(canEditEngine)

	return v.validateEngineReference(ctx, canEditEngine)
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

	if v.includes(locationField) {
		v.validateLocation()
	}

	touchesFullName := v.includes(fullNameField)
	if touchesFullName &&
		item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_BRAND && len(item.GetFullName()) > 0 {
		v.add(fullNameField, "full_name can be used only for brand")
	}

	if !v.isVehicleOrEngine {
		v.rejectVehicleFields()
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
			return fmt.Errorf("items.validateNames: IsValidString: %w", err)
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
			return fmt.Errorf("items.validateNames: IsValidString: %w", err)
		}

		v.add(fullNameField, problems...)
	}

	return v.validateCatname(ctx)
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
				return fmt.Errorf("items.validateBodyAndSpec: IsValidString: %w", err)
			}

			v.add(bodyField, problems...)
		} else if len(item.GetBody()) > 0 {
			v.add(bodyField, "body can be used only with vehicle or engine")
		}
	}

	return v.validateSpec(ctx)
}

func (v *itemValidation) validateModelYears() error {
	item := v.item

	if err := v.validateModelYear(beginModelYearField, &item.BeginModelYear, 0, item.GetEndModelYear()); err != nil {
		return err
	}

	if err := v.validateModelFraction(beginModelYearFractionField, &item.BeginModelYearFraction); err != nil {
		return err
	}

	if err := v.validateModelYear(endModelYearField, &item.EndModelYear, item.GetBeginModelYear(), 0); err != nil {
		return err
	}

	return v.validateModelFraction(endModelYearFractionField, &item.EndModelYearFraction)
}

func (v *itemValidation) validateModelYear(field string, year *int32, minYear, maxYear int32) error {
	if !v.includes(field) || *year <= 0 {
		return nil
	}

	if !v.isVehicleOrEngine {
		v.add(field, field+" can be used only with vehicle or engine")

		return nil
	}

	if minYear <= 0 {
		minYear = schema.ItemYearMin
	}

	if maxYear <= 0 {
		maxYear = schema.ItemYearMax
	}

	filter := validation.InputFilter{
		Validators: []validation.ValidatorInterface{&validation.Between{Min: minYear, Max: maxYear}},
	}
	value, problems, err := filter.IsValidInt32(*year)
	*year = value

	if err != nil {
		return fmt.Errorf("validate model year: %w", err)
	}

	v.add(field, problems...)

	return nil
}

func (v *itemValidation) validateModelFraction(field string, fraction *string) error {
	if !v.includes(field) || *fraction == "" {
		return nil
	}

	if !v.isVehicleOrEngine {
		v.add(field, field+" can be used only with vehicle or engine")

		return nil
	}

	filter := validation.InputFilter{
		Filters: []validation.FilterInterface{&validation.StringTrimFilter{}},
		Validators: []validation.ValidatorInterface{
			&validation.InArray{HaystackString: []string{"¼", "½", "¾"}},
		},
	}
	value, problems, err := filter.IsValidString(*fraction)
	*fraction = value

	if err != nil {
		return fmt.Errorf("validate model year fraction: %w", err)
	}

	v.add(field, problems...)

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
			return fmt.Errorf("items.validateProduction: begin year: %w", err)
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
			return fmt.Errorf("items.validateProduction: begin month: %w", err)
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
			return fmt.Errorf("items.validateProduction: end year: %w", err)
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
			return fmt.Errorf("items.validateProduction: end month: %w", err)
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
			return fmt.Errorf("items.validateProduction: production count: %w", err)
		}

		item.GetProduced().Value = produced

		v.add(producedField, problems...)
	}

	return nil
}

func (v *itemValidation) validateSpec(ctx context.Context) error {
	if !v.includes(specIDField) {
		return nil
	}

	item := v.item
	if !v.isVehicleOrEngine {
		if item.GetSpecId() > 0 {
			v.add(specIDField, "spec_id can be used only with vehicle or engine")
		}

		if item.GetSpecInherit() {
			v.add("spec_inherit", "spec_inherit can be used only with vehicle or engine")
		}

		return nil
	}

	if item.GetSpecId() == 0 {
		return nil
	}

	exists, err := v.repository.SpecExists(ctx, item.GetSpecId())
	if err != nil {
		return fmt.Errorf("check specification: %w", err)
	}

	if !exists {
		v.add(specIDField, fmt.Sprintf("spec `%d` not found", item.GetSpecId()))
	}

	return nil
}

func (v *itemValidation) validateEngineReference(ctx context.Context, canEditEngine bool) error {
	if !v.includes(engineItemIDField) {
		return nil
	}

	item := v.item
	engineID := item.GetEngineItemId()

	switch {
	case engineID < 0:
		v.add(engineItemIDField, "engine_item_id must be non-negative")
	case item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_VEHICLE:
		if item.GetId() > 0 || engineID > 0 {
			v.add(engineItemIDField, "engine_item_id can be used only for vehicle")
		}
	case !canEditEngine && (item.GetId() > 0 || engineID > 0):
		v.add(engineItemIDField, grpcerrors.PermissionDeniedMessage)
	case engineID > 0:
		exists, err := v.repository.Exists(ctx, query.ItemListOptions{
			ItemID: engineID,
			TypeID: []schema.ItemTableItemTypeID{schema.ItemTableItemTypeIDEngine},
		})
		if err != nil {
			return fmt.Errorf("check engine: %w", err)
		}

		if !exists {
			v.add(engineItemIDField, fmt.Sprintf("engine `%d` not found", engineID))
		}
	}

	return nil
}

func (v *itemValidation) validateEngineInheritance(canEditEngine bool) {
	item := v.item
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
}

func (v *itemValidation) validateGroup(ctx context.Context) error {
	item := v.item
	if v.includes(isGroupField) {
		switch item.GetItemTypeId() {
		case pb.ItemType_ITEM_TYPE_VEHICLE, pb.ItemType_ITEM_TYPE_ENGINE, pb.ItemType_ITEM_TYPE_UNKNOWN:
			if item.GetId() > 0 {
				_, err := v.repository.ItemParent(ctx, &query.ItemParentListOptions{
					ParentID: item.GetId(),
				}, items.ItemParentFields{})
				if err != nil && !errors.Is(err, items.ErrItemNotFound) {
					return fmt.Errorf("load parent item: %w", err)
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

	return nil
}

func (v *itemValidation) validateCatname(ctx context.Context) error {
	if !v.includes(catnameField) {
		return nil
	}

	item := v.item
	if item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_CATEGORY && item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_BRAND {
		if item.GetCatname() != "" {
			v.add(catnameField, "catname can be used only for brand or category")
		}

		return nil
	}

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

	catname, problems, err := catnameInputFilter.IsValidString(item.GetCatname())
	item.Catname = catname

	if err != nil {
		return fmt.Errorf("validate catalogue name: %w", err)
	}

	v.add(catnameField, problems...)

	if len(problems) > 0 {
		return nil
	}

	exists, err := v.repository.Exists(
		ctx,
		query.ItemListOptions{Catname: item.GetCatname(), ExcludeID: item.GetId()},
	)
	if err != nil {
		return fmt.Errorf("check catalogue name: %w", err)
	}

	if exists {
		v.add(catnameField, fmt.Sprintf("`%s` already exists", item.GetCatname()))
	}

	return nil
}

func (v *itemValidation) rejectVehicleFields() {
	item := v.item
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

func (v *itemValidation) validateLocation() {
	location := v.item.GetLocation()
	if location == nil {
		return
	}

	if v.item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_FACTORY &&
		v.item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_MUSEUM {
		v.add(locationField, "location can be used only for factory or museum")

		return
	}

	lat, lon := location.GetLatitude(), location.GetLongitude()
	if !(lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180) {
		v.add(locationField, "invalid coordinates")
	}
}

// JSON PATCH expands location into leaf paths. The repository replaces the coordinate pair together.
func itemUpdateMask(mask *fieldmaskpb.FieldMask) (*fieldmaskpb.FieldMask, error) {
	const (
		latitude  = "location.latitude"
		longitude = "location.longitude"
	)

	paths := mask.GetPaths()
	if len(paths) == 0 {
		return nil, status.Error(codes.InvalidArgument, "empty item update mask")
	}

	if !slices.ContainsFunc(paths, func(path string) bool { return strings.HasPrefix(path, "location.") }) {
		return mask, nil
	}

	if !slices.Contains(paths, latitude) || !slices.Contains(paths, longitude) {
		return nil, status.Error(codes.InvalidArgument, "location requires latitude and longitude")
	}

	result := make([]string, 0, len(paths))
	for _, path := range paths {
		switch path {
		case locationField, latitude, longitude:
		default:
			if strings.HasPrefix(path, "location.") {
				return nil, status.Error(codes.InvalidArgument, "unknown location field")
			}

			result = append(result, path)
		}
	}

	return &fieldmaskpb.FieldMask{Paths: append(result, locationField)}, nil
}
