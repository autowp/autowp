package items

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/transport/grpc/itemmapper"
	"github.com/autowp/goautowp/internal/users"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const vehicleTypesField = "vehicle_type_ids"

func editConflict() error {
	return status.Error(codes.Aborted, "item changed since loading")
}

func saveVehicleTypes(ctx context.Context, edit *items.Edit, in *pb.UpdateItemRequest) error {
	item := in.GetItem()

	old, next := in.GetPreviousVehicleTypeIds(), item.GetVehicleTypeIds()
	if !validCreationIDs(old) || !validCreationIDs(next) ||
		(item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_TWINS && item.GetItemTypeId() != pb.ItemType_ITEM_TYPE_VEHICLE) {
		return status.Error(codes.InvalidArgument, invalidVehicleTypeIDs)
	}

	rows, err := edit.ItemVehicleTypes(ctx, item.GetId(), 0)
	if err != nil {
		return fmt.Errorf("load vehicle types: %w", err)
	}

	current := make([]int64, 0, len(rows))
	for _, row := range rows {
		current = append(current, row.VehicleTypeID)
	}

	slices.Sort(current)
	slices.Sort(old)
	slices.Sort(next)

	if !slices.Equal(current, old) {
		return editConflict()
	}

	if slices.Equal(current, next) {
		return nil
	}

	if err := edit.ReplaceVehicleTypes(ctx, item.GetId(), next); err != nil {
		return fmt.Errorf("save vehicle types: %w", err)
	}

	return nil
}

func (s *Server) SaveItemLanguages(
	ctx context.Context,
	in *pb.SaveItemLanguagesRequest,
) (*pb.SaveItemLanguagesResponse, error) {
	user, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !slices.Contains(user.Roles, users.RoleModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if err := s.validateLanguages(in); err != nil {
		return nil, err
	}

	var result *pb.ItemLanguages

	err = s.writeItem(ctx, in.GetItemId(), func(write *itemWrite) error {
		current, err := itemLanguages(ctx, write.edit.Repository, write.edit.LanguageStorage(), in.GetItemId())
		if err != nil {
			return err
		}

		byLanguage := make(map[string]*pb.ItemLanguage)
		for _, row := range current.GetItems() {
			byLanguage[row.GetLanguage()] = row
		}

		for _, change := range in.GetChanges() {
			value := change.GetValue()

			previous := byLanguage[value.GetLanguage()]
			if previous == nil {
				previous = &pb.ItemLanguage{ItemId: in.GetItemId(), Language: value.GetLanguage()}
			}

			if !proto.Equal(previous, change.GetPrevious()) {
				return editConflict()
			}

			if err := s.updateLanguage(ctx, write, value, user.UserID); err != nil {
				return err
			}
		}

		result, err = itemLanguages(ctx, write.edit.Repository, write.edit.LanguageStorage(), in.GetItemId())

		return err
	})
	if err != nil {
		return nil, err
	}

	return &pb.SaveItemLanguagesResponse{Items: result.GetItems()}, nil
}

func (s *Server) validateLanguages(in *pb.SaveItemLanguagesRequest) error {
	invalid := status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	if in.GetItemId() <= 0 || len(in.GetChanges()) == 0 {
		return invalid
	}

	seen := make(map[string]bool)

	for _, change := range in.GetChanges() {
		value := change.GetValue()
		if value.GetItemId() != in.GetItemId() || seen[value.GetLanguage()] || change.GetPrevious() == nil {
			return invalid
		}

		seen[value.GetLanguage()] = true

		problems, err := validateItemLanguage(value, s.contentLanguages)
		if err != nil {
			return status.Error(codes.Internal, err.Error())
		}

		if len(problems) > 0 {
			return grpcerrors.FieldViolations(problems)
		}
	}

	return nil
}

func (s *Server) SaveItemLinks(ctx context.Context, in *pb.SaveItemLinksRequest) (*pb.SaveItemLinksResponse, error) {
	user, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !slices.Contains(user.Roles, users.RoleCarsModer) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	if in.GetItemId() <= 0 || len(in.GetChanges()) == 0 {
		return nil, status.Error(codes.InvalidArgument, invalidItemID)
	}

	var result *pb.SaveItemLinksResponse

	err = s.repository.WithEdit(ctx, in.GetItemId(), nil, func(edit *items.Edit) error {
		rows, err := edit.LockedLinks(ctx, in.GetItemId())
		if err != nil {
			return fmt.Errorf("read previous links: %w", err)
		}

		current := make(map[int64]*pb.ItemLink)
		for _, row := range rows {
			current[row.ID] = itemmapper.LinkToProto(row)
		}

		for _, change := range in.GetChanges() {
			if err := applyLink(ctx, edit, in.GetItemId(), current, change); err != nil {
				return err
			}

			delete(current, change.GetPrevious().GetId())
		}

		saved, err := edit.Links(ctx, &query.LinkListOptions{ItemID: in.GetItemId()})
		if err != nil {
			return fmt.Errorf("read saved links: %w", err)
		}

		result = &pb.SaveItemLinksResponse{Items: itemmapper.LinksToProto(saved)}

		return nil
	})
	if errors.Is(err, items.ErrItemNotFound) {
		return nil, status.Error(codes.NotFound, invalidItemID)
	}

	if err != nil {
		if st, ok := status.FromError(err); ok {
			return nil, st.Err()
		}

		return nil, status.Error(codes.Internal, err.Error())
	}

	return result, nil
}

func applyLink(
	ctx context.Context,
	edit *items.Edit,
	id int64,
	current map[int64]*pb.ItemLink,
	change *pb.SaveItemLinksRequest_Change,
) error {
	previous, value := change.GetPrevious(), change.GetValue()
	if previous != nil && !proto.Equal(current[previous.GetId()], previous) {
		return editConflict()
	}

	if value == nil {
		if previous == nil {
			return status.Error(codes.InvalidArgument, invalidLinkID)
		}

		if err := edit.DeleteLink(ctx, previous.GetId()); err != nil {
			return fmt.Errorf("delete link: %w", err)
		}

		return nil
	}

	if value.GetItemId() != id || value.GetId() != previous.GetId() {
		return status.Error(codes.InvalidArgument, invalidLinkID)
	}

	problems, err := validateItemLink(value)
	if err != nil {
		return fmt.Errorf("validate link: %w", err)
	}

	if len(problems) > 0 {
		return grpcerrors.FieldViolations(problems)
	}

	row := schema.LinkRow{
		ID:     value.GetId(),
		Name:   value.GetName(),
		URL:    value.GetUrl(),
		Type:   value.GetType(),
		ItemID: id,
	}
	if previous == nil {
		if _, err := edit.CreateLink(ctx, row); err != nil {
			return fmt.Errorf("create link: %w", err)
		}
	} else if err := edit.UpdateLink(ctx, row); err != nil {
		return fmt.Errorf("update link: %w", err)
	}

	return nil
}
