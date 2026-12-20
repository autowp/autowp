package traffic

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/ban"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/traffic"
	"github.com/autowp/goautowp/internal/transport/extraction"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/transport/grpc/userextractor"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const trafficTopLimit = 50

type Server struct {
	pb.UnimplementedTrafficServer

	auth            *authn.Service
	usersRepository *users.Repository
	userExtractor   *userextractor.Extractor
	traffic         *traffic.Repository
}

func NewServer(
	auth *authn.Service,
	usersRepository *users.Repository,
	userExtractor *userextractor.Extractor,
	traffic *traffic.Repository,
) *Server {
	return &Server{
		auth:            auth,
		usersRepository: usersRepository,
		userExtractor:   userExtractor,
		traffic:         traffic,
	}
}

func (s *Server) GetTrafficTop(
	ctx context.Context,
	_ *emptypb.Empty,
) (*pb.TrafficTopResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	items, err := s.traffic.Monitoring.ListOfTop(ctx, trafficTopLimit)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return s.extractTop(ctx, userCtx, items)
}

func (s *Server) DeleteTrafficBlacklistItem(
	ctx context.Context,
	in *pb.DeleteTrafficBlacklistItemRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleUsersModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	ip := net.ParseIP(in.GetIpAddress())
	if ip == nil {
		return nil, status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	err = s.traffic.Ban.Remove(ctx, ip)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) DeleteTrafficWhitelistItem(
	ctx context.Context,
	in *pb.DeleteTrafficWhitelistItemRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	ip := net.ParseIP(in.GetIpAddress())
	if ip == nil {
		return nil, status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	err = s.traffic.Whitelist.Remove(ctx, ip)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) CreateTrafficBlacklistItem(
	ctx context.Context,
	in *pb.CreateTrafficBlacklistItemRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleUsersModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	item := in.GetItem()

	ip := net.ParseIP(item.GetIpAddress())
	if ip == nil {
		return nil, status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	duration := time.Hour * time.Duration(item.GetPeriod())

	err = s.traffic.Ban.Add(ctx, ip, duration, userCtx.UserID, item.GetReason())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) CreateTrafficWhitelistItem(
	ctx context.Context,
	in *pb.CreateTrafficWhitelistItemRequest,
) (*emptypb.Empty, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	item := in.GetItem()

	ip := net.ParseIP(item.GetIpAddress())
	if ip == nil {
		return nil, status.Errorf(codes.InvalidArgument, grpcerrors.InvalidArgumentMessage)
	}

	const whitelistTimeout = 30 * time.Second

	ctx, cancel := context.WithTimeout(ctx, whitelistTimeout)
	defer cancel()

	err = s.traffic.Whitelist.AddAndUnban(ctx, ip)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, status.FromContextError(err).Err()
	}

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &emptypb.Empty{}, nil
}

func (s *Server) GetTrafficWhitelistItems(
	ctx context.Context,
	in *pb.GetTrafficWhitelistItemsRequest,
) (*pb.TrafficWhitelistItems, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	if !util.Contains(userCtx.Roles, users.RoleModer) {
		return nil, status.Errorf(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	list, pages, err := s.traffic.Whitelist.List(ctx, in.GetPage())
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	result := make([]*pb.TrafficWhitelistItem, len(list))
	for idx, i := range list {
		result[idx] = &pb.TrafficWhitelistItem{
			IpAddress:   i.IP.String(),
			Description: i.Description,
			SourceId:    i.SourceID,
		}
	}

	return &pb.TrafficWhitelistItems{
		Items: result,
		Paginator: &pb.Pages{
			PageCount:      pages.PageCount,
			Current:        pages.Current,
			TotalItemCount: pages.TotalItemCount,
		},
	}, nil
}

func (s *Server) extractTop(
	ctx context.Context,
	userCtx authn.User,
	items []traffic.ListOfTopItem,
) (*pb.TrafficTopResponse, error) {
	result := make([]*pb.TrafficTopItem, len(items))
	lookups := make([]func(context.Context) error, 0, 2*len(items))

	for idx, item := range items {
		count, err := util.Count32(int64(item.Count))
		if err != nil {
			return nil, fmt.Errorf("traffic.extractTop: Count32: %w", err)
		}

		resultRow := &pb.TrafficTopItem{
			IpAddress: item.IP.String(),
			Count:     count,
			WhoisUrl:  "https://nic.ru/whois/?query=" + url.QueryEscape(item.IP.String()),
		}
		result[idx] = resultRow

		// Flatten both independent reads for every IP into the same bounded queue.
		// The user lookup/extraction stays in the ban branch and inherits its slot.
		lookups = append(lookups, func(ctx context.Context) error {
			return s.setTopBan(ctx, item, resultRow, userCtx)
		}, func(ctx context.Context) error {
			inWhitelist, err := s.traffic.Whitelist.Exists(ctx, item.IP)
			if err != nil {
				return fmt.Errorf("traffic.extractTop: Exists: %w", err)
			}

			resultRow.InWhitelist = inWhitelist

			return nil
		})
	}

	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.TrafficTopResponse{
		Items: result,
	}, nil
}

func (s *Server) setTopBan(
	ctx context.Context,
	item traffic.ListOfTopItem,
	resultRow *pb.TrafficTopItem,
	userCtx authn.User,
) error {
	banItem, banErr := s.traffic.Ban.Get(ctx, item.IP)
	if banErr != nil && !errors.Is(banErr, ban.ErrBanItemNotFound) {
		return fmt.Errorf("load ban: %w", banErr)
	}

	var (
		user *schema.UsersRow
		err  error
	)

	if banItem != nil {
		resultRow.NetworkBan = banItem.Network

		var extractedUser *pb.User

		if banItem.ByUserID > 0 {
			user, err = s.usersRepository.User(ctx, &query.UserListOptions{
				ID: banItem.ByUserID,
			}, users.UserFields{}, users.OrderByNone)
			if err != nil && !errors.Is(err, users.ErrUserNotFound) {
				return fmt.Errorf("load banning user: %w", err)
			}

			if user != nil {
				extractedUser, err = s.userExtractor.Extract(
					ctx,
					user,
					nil,
					userCtx.UserID,
					userCtx.Roles,
				)
				if err != nil {
					return fmt.Errorf("extract banning user: %w", err)
				}
			}
		}

		resultRow.Ban = &pb.BanItem{
			Until:    timestamppb.New(banItem.Until),
			ByUserId: banItem.ByUserID,
			ByUser:   extractedUser,
			Reason:   banItem.Reason,
		}
	}

	return nil
}
