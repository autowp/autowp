package items

import (
	"context"
	"fmt"
	"slices"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/transport/grpc/itemmapper"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const parentTranslationPrefix = "translations."

type parentPatch struct {
	value         *pb.ItemParent
	catname, kind bool
	names         map[string]string
	original      map[string]string
}

func (s *Server) UpdateItemParent(
	ctx context.Context,
	in *pb.UpdateItemParentRequest,
) (*pb.UpdateItemParentResponse, error) {
	user, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	patch, err := s.parentPatch(in, user.Roles)
	if err != nil {
		return nil, err
	}

	var (
		result  *pb.ItemParent
		changed bool
	)

	err = s.repository.WithParentEdit(
		ctx,
		patch.value.GetItemId(),
		patch.value.GetParentId(),
		patch.kind || patch.catname,
		func(edit *items.Edit, row *schema.ItemParentRow) error {
			var saveErr error

			result, changed, saveErr = patch.apply(ctx, edit, row)

			return saveErr
		},
	)
	if err != nil {
		return nil, parentEditError(err)
	}

	if changed {
		s.flushHierarchy(ctx, result.GetItemId())
	}

	return &pb.UpdateItemParentResponse{ItemParent: result}, nil
}

func parentEditError(err error) error {
	if st, ok := status.FromError(err); ok {
		return st.Err()
	}

	return hierarchyError(err)
}

func (s *Server) parentPatch(in *pb.UpdateItemParentRequest, roles []string) (*parentPatch, error) {
	value := in.GetItemParent()
	paths := in.GetUpdateMask().GetPaths()

	invalid := status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	if len(paths) == 0 || value.GetItemId() <= 0 || value.GetParentId() <= 0 {
		return nil, invalid
	}

	original, err := parentExpectedRevisions(in)
	if err != nil {
		return nil, err
	}

	patch := &parentPatch{value: value, original: original}

	for _, path := range paths {
		switch path {
		case typeField:
			patch.kind = true
		case parentCatnameField:
			patch.catname = true
		case "translations":
		default:
			return nil, invalid
		}
	}

	if patch.kind || patch.catname {
		if err := patch.validateMetadata(roles); err != nil {
			return nil, err
		}
	}

	if slices.Contains(paths, "translations") {
		if !slices.Contains(roles, users.RoleModer) {
			return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
		}

		if err := patch.validateNames(s.contentLanguages); err != nil {
			return nil, err
		}
	}

	return patch, nil
}

func parentExpectedRevisions(in *pb.UpdateItemParentRequest) (map[string]string, error) {
	previous := in.GetPrevious()
	if previous == nil {
		return in.GetExpectedRevisions(), nil
	}

	value := in.GetItemParent()
	if len(in.GetExpectedRevisions()) != 0 || previous.GetItemId() != value.GetItemId() ||
		previous.GetParentId() != value.GetParentId() {
		return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	original := map[string]string{
		typeField:          util.TextRevision(previous.GetType().String()),
		parentCatnameField: util.TextRevision(previous.GetCatname()),
	}
	for _, name := range previous.GetTranslations() {
		key := parentTranslationPrefix + name.GetLanguage()
		if _, duplicate := original[key]; duplicate {
			return nil, status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
		}

		original[key] = util.TextRevision(name.GetName())
	}

	return original, nil
}

func (p *parentPatch) validateMetadata(roles []string) error {
	if p.kind && p.original[typeField] == "" || p.catname && p.original[parentCatnameField] == "" {
		return status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	if !slices.Contains(roles, users.RoleCarsModer) {
		return status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	value := p.value
	if !p.kind {
		value.Type = pb.ItemParentType_ITEM_TYPE_DEFAULT
	}

	if !p.catname {
		value.Catname = ""
	}

	problems, err := validateItemParent(value)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}

	if len(problems) > 0 {
		return grpcerrors.FieldViolations(problems)
	}

	return nil
}

func (p *parentPatch) validateNames(languages []string) error {
	invalid := status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	p.names = make(map[string]string)

	if len(p.value.GetTranslations()) == 0 {
		return invalid
	}

	for _, name := range p.value.GetTranslations() {
		lang := name.GetLanguage()
		if p.original[parentTranslationPrefix+lang] == "" || !slices.Contains(languages, lang) {
			return invalid
		}

		if _, exists := p.names[lang]; exists {
			return invalid
		}

		problems, err := validateItemParentLanguage(name)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if len(problems) > 0 {
			for _, problem := range problems {
				problem.Field = parentTranslationPrefix + lang
			}

			return grpcerrors.FieldViolations(problems)
		}

		p.names[lang] = name.GetName()
	}

	return nil
}

func (p *parentPatch) apply(
	ctx context.Context,
	edit *items.Edit,
	row *schema.ItemParentRow,
) (*pb.ItemParent, bool, error) {
	changed, err := p.updateRelation(ctx, edit, row)
	if err != nil {
		return nil, false, err
	}

	names, err := parentTranslations(ctx, edit.Repository, row.ItemID, row.ParentID)
	if err != nil {
		return nil, false, err
	}

	updated, err := p.updateNames(ctx, edit, row, names)
	if err != nil {
		return nil, false, err
	}

	if updated {
		names, err = parentTranslations(ctx, edit.Repository, row.ItemID, row.ParentID)
		if err != nil {
			return nil, false, err
		}
	}

	result := &pb.ItemParent{
		ItemId:       row.ItemID,
		ParentId:     row.ParentID,
		Catname:      row.Catname,
		Type:         itemmapper.ParentTypeToProto(row.Type),
		Translations: names,
	}

	return result, changed || updated, nil
}

func (p *parentPatch) updateRelation(ctx context.Context, edit *items.Edit, row *schema.ItemParentRow) (bool, error) {
	kind, catname := row.Type, row.Catname
	if p.kind {
		kind = itemmapper.ParentTypeFromProto(p.value.GetType())
		if kind != row.Type &&
			p.original[typeField] != util.TextRevision(itemmapper.ParentTypeToProto(row.Type).String()) {
			return false, editConflict()
		}
	}

	if p.catname {
		catname = p.value.GetCatname()
		if catname != row.Catname && p.original[parentCatnameField] != util.TextRevision(row.Catname) {
			return false, editConflict()
		}
	}

	if kind == row.Type && catname == row.Catname {
		return false, nil
	}

	changed, err := edit.UpdateItemParent(ctx, row, kind, catname)
	if err != nil {
		return false, fmt.Errorf("update parent relation: %w", err)
	}

	return changed, nil
}

func (p *parentPatch) updateNames(
	ctx context.Context,
	edit *items.Edit,
	row *schema.ItemParentRow,
	names []*pb.ItemParentLanguage,
) (bool, error) {
	current := make(map[string]string, len(names))
	for _, name := range names {
		current[name.GetLanguage()] = name.GetName()
	}

	changed := false

	for lang, name := range p.names {
		if current[lang] == name {
			continue
		}

		if util.TextRevision(current[lang]) != p.original[parentTranslationPrefix+lang] {
			return false, editConflict()
		}

		if err := edit.SetParentName(ctx, row, lang, name); err != nil {
			return false, fmt.Errorf("update parent translation %s: %w", lang, err)
		}

		changed = true
	}

	return changed, nil
}
