package items

import (
	"context"
	"errors"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/items"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/transport/grpc/itemmapper"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *Server) GetCataloguePath(
	ctx context.Context,
	in *pb.GetCataloguePathRequest,
) (*pb.GetCataloguePathResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) &&
		(requestsModeratorOnlyFields(itemmapper.FieldsFromProto(in.GetFields())) ||
			requestsModeratorOnlyFields(itemmapper.FieldsFromProto(in.GetLeafFields()))) {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	path, err := splitItemPath(in.GetBrand(), in.GetPath())
	if err != nil {
		return nil, err
	}

	if len(path) == 0 {
		return nil, status.Error(codes.InvalidArgument, "missing path")
	}

	nodes, err := s.repository.ResolveCataloguePath(ctx, in.GetBrand(), path)
	if errors.Is(err, items.ErrItemNotFound) {
		return nil, status.Error(codes.NotFound, err.Error())
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	last := nodes[len(path)]

	fields := in.GetFields()
	if !last.IsGroup && in.GetLeafFields() != nil {
		fields = in.GetLeafFields()
	}

	crumbs, err := s.catalogueItems(
		ctx,
		nodes[:len(path)],
		&pb.ItemFields{NameHtml: true, NameText: true},
		in.GetLanguage(),
		userCtx,
	)
	if err != nil {
		return nil, err
	}

	current, err := s.catalogueItems(ctx, nodes[len(path):], fields, in.GetLanguage(), userCtx)
	if err != nil {
		return nil, err
	}

	crumbs[last.ID] = current[last.ID]

	result := &pb.GetCataloguePathResponse{Brand: crumbs[nodes[0].ID]}
	for index, segment := range path {
		node := nodes[index+1]
		result.Path = append(result.Path, &pb.ItemParent{
			ItemId: node.ID, ParentId: nodes[index].ID, Catname: segment,
			Type: itemmapper.ParentTypeToProto(node.Type), Item: crumbs[node.ID],
		})
	}

	return result, nil
}

func (s *Server) catalogueItems(
	ctx context.Context,
	nodes []items.CataloguePathNode,
	fields *pb.ItemFields,
	lang string,
	userCtx authn.User,
) (map[int64]*pb.Item, error) {
	ids := make([]int64, len(nodes))
	for index, node := range nodes {
		ids[index] = node.ID
	}

	rows, _, err := s.repository.List(
		ctx,
		&query.ItemListOptions{ItemIDs: ids, Language: lang},
		itemmapper.FieldsFromProto(fields),
		items.OrderByNone,
		false,
	)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	if len(rows) != len(ids) {
		return nil, status.Error(codes.NotFound, items.ErrItemNotFound.Error())
	}

	extracted, err := s.extractor.ExtractRows(ctx, rows, fields, lang, userCtx)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result := make(map[int64]*pb.Item, len(rows))
	for _, row := range extracted {
		result[row.GetId()] = row
	}

	return result, nil
}
