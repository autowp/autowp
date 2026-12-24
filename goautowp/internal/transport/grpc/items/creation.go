package items

import (
	"context"
	"errors"
	"fmt"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/audit"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/transport/grpc/itemmapper"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

type itemCreation struct {
	request     *pb.CreateItemRequest
	user        authn.User
	id          int64
	parentWrite itemWrite
	rows        map[int64]*items.Item
}

func validCreationIDs(ids []int64) bool {
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return false
		}

		seen[id] = true
	}

	return true
}

func validateCreation(req *pb.CreateItemRequest, user authn.User) error {
	invalid := status.Error(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	if req.GetItem() == nil || req.GetParentId() < 0 || !validCreationIDs(req.GetVehicleTypeIds()) ||
		!validCreationIDs(req.GetChildIds()) || !validCreationIDs(req.GetPictureIds()) {
		return invalid
	}

	children, pictures := len(req.GetChildIds()), len(req.GetPictureIds())
	switch req.GetMode() {
	case pb.CreateItemRequest_MODE_UNSPECIFIED:
		if children+pictures != 0 {
			return invalid
		}
	case pb.CreateItemRequest_MODE_GROUP_CHILDREN:
		if req.GetParentId() == 0 || children == 0 || pictures != 0 {
			return invalid
		}

		req.GetItem().IsGroup = true
	case pb.CreateItemRequest_MODE_GROUP_PICTURES:
		if !util.Contains(user.Roles, users.RolePicturesModer) {
			return status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
		}

		if req.GetParentId() == 0 || pictures == 0 || children != 0 {
			return invalid
		}
	default:
		return invalid
	}

	return nil
}

func (s *Server) prepareCreation(ctx context.Context, edit *items.Edit, creation *itemCreation) error {
	req := creation.request
	if req.GetParentId() == 0 && len(req.GetVehicleTypeIds()) == 0 {
		return nil
	}

	if err := edit.LockHierarchy(ctx); err != nil {
		return fmt.Errorf("prepare creation: %w", err)
	}

	if req.GetMode() != pb.CreateItemRequest_MODE_GROUP_PICTURES {
		return nil
	}

	id := req.GetParentId()

	err := edit.WithEdit(ctx, id, s.attrsRepository.UpdateEngineValuesTx, func(parent *items.Edit) error {
		row, err := parent.Item(ctx, &query.ItemListOptions{ItemID: id}, nil)
		if err != nil {
			return fmt.Errorf("load parent: %w", err)
		}

		if (row.ItemTypeID != schema.ItemTableItemTypeIDVehicle && row.ItemTypeID != schema.ItemTableItemTypeIDEngine) ||
			row.ItemTypeID != itemmapper.TypeFromProto(req.GetItem().GetItemTypeId()) {
			return status.Error(codes.InvalidArgument, invalidItemID)
		}

		if row.IsGroup {
			return nil
		}

		creation.parentWrite.edit = parent

		return s.updateMetadata(ctx, &creation.parentWrite, &pb.UpdateItemRequest{
			Item: &pb.Item{Id: id, IsGroup: true}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{isGroupField}},
		}, creation.user.UserID, creation.user.Roles)
	})

	return errutil.Wrap(err, "prepare picture group")
}

func (s *Server) linkCreatedItem(ctx context.Context, edit *items.Edit, creation *itemCreation) error {
	req := creation.request
	for _, id := range req.GetVehicleTypeIds() {
		if err := edit.AddItemVehicleType(ctx, creation.id, id); err != nil {
			return fmt.Errorf("set vehicle type: %w", err)
		}
	}

	if req.GetParentId() == 0 {
		return nil
	}

	creation.rows = make(map[int64]*items.Item)
	if err := s.applyCreationParent(
		ctx,
		edit,
		creation,
		items.ParentChange{ItemID: creation.id, To: req.GetParentId(), Type: schema.ItemParentTypeDefault},
	); err != nil {
		return err
	}

	for _, child := range req.GetChildIds() {
		if err := s.applyCreationParent(
			ctx,
			edit,
			creation,
			items.ParentChange{ItemID: child, From: req.GetParentId(), To: creation.id},
		); err != nil {
			return err
		}
	}

	if len(req.GetPictureIds()) > 0 {
		err := edit.MoveGroupPictures(ctx, req.GetParentId(), creation.id, creation.user.UserID, req.GetPictureIds())

		return errutil.Wrap(err, "group pictures")
	}

	return nil
}

func (s *Server) applyCreationParent(
	ctx context.Context,
	edit *items.Edit,
	creation *itemCreation,
	change items.ParentChange,
) error {
	change.BuildEvent = func(repo *items.Repository) (audit.Event, error) {
		return s.hierarchyEvent(ctx, repo, change, creation.user.UserID, creation.rows)
	}

	changed, err := edit.ChangeParentTx(ctx, change, s.attrsRepository.UpdateActualValuesTx)
	if errors.Is(err, items.ErrParentMissing) {
		return status.Error(codes.FailedPrecondition, invalidHierarchyIDs)
	}

	if err != nil {
		return hierarchyError(err)
	}

	if !changed {
		return status.Error(codes.FailedPrecondition, invalidHierarchyIDs)
	}

	return nil
}

func (s *Server) finishCreation(ctx context.Context, creation *itemCreation) {
	parent := creation.request.GetParentId()
	if parent == 0 {
		return
	}

	s.flushHierarchy(ctx, parent)
	s.notifyHierarchy(ctx, items.ParentChange{ItemID: creation.id, To: parent}, creation.user.UserID, creation.rows)

	if creation.parentWrite.notify != nil {
		followup, cancel := context.WithTimeout(context.WithoutCancel(ctx), itemFollowupTimeout)
		defer cancel()

		if err := creation.parentWrite.notify(followup); err != nil {
			logging.Warnf("notify group change %d: %s", parent, err)
		}
	}
}
