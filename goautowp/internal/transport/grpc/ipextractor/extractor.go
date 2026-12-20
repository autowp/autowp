package ipextractor

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/ban"
	"github.com/autowp/goautowp/internal/logging"
	"github.com/autowp/goautowp/internal/query"
	"github.com/autowp/goautowp/internal/transport/grpc/userextractor"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Extractor struct {
	banRepository  *ban.Repository
	userRepository *users.Repository
	userExtractor  *userextractor.Extractor
}

func New(
	banRepository *ban.Repository,
	userRepository *users.Repository,
	userExtractor *userextractor.Extractor,
) *Extractor {
	return &Extractor{
		banRepository:  banRepository,
		userRepository: userRepository,
		userExtractor:  userExtractor,
	}
}

func (s *Extractor) Extract(
	ctx context.Context, ip net.IP, fields map[string]bool, userID int64, roles []string,
) (*pb.IP, error) {
	result := pb.IP{
		Address: ip.String(),
	}

	_, ok := fields["hostname"]
	if ok {
		host, err := net.DefaultResolver.LookupAddr(ctx, ip.String())
		if err != nil {
			logging.Errorf("LookupAddr error: %v", err.Error())
		}

		if len(host) > 0 {
			result.Hostname = host[0]
		}
	}

	_, ok = fields["blacklist"]

	if ok {
		canView := len(roles) > 0 && util.Contains(roles, users.RoleModer)

		if canView {
			blacklist, err := s.lookupBlacklist(ctx, ip, userID, roles)
			if err != nil {
				return nil, err
			}

			result.Blacklist = blacklist
		}
	}

	_, ok = fields["rights"]
	if ok {
		canBan := len(roles) > 0 && util.Contains(roles, users.RoleUsersModer)

		result.Rights = &pb.IPRights{
			AddToBlacklist:      canBan,
			RemoveFromBlacklist: canBan,
		}
	}

	return &result, nil
}

func (s *Extractor) lookupBlacklist(ctx context.Context, ip net.IP, userID int64, roles []string) (*pb.BanItem, error) {
	var blacklist *pb.BanItem

	banItem, err := s.banRepository.Get(ctx, ip)
	if err != nil && !errors.Is(err, ban.ErrBanItemNotFound) {
		return nil, fmt.Errorf("lookup blacklist: %w", err)
	}

	if banItem != nil {
		blacklist = &pb.BanItem{
			Until:    timestamppb.New(banItem.Until),
			ByUserId: banItem.ByUserID,
			ByUser:   nil,
			Reason:   banItem.Reason,
		}

		user, err := s.userRepository.User(
			ctx,
			&query.UserListOptions{ID: banItem.ByUserID},
			users.UserFields{},
			users.OrderByNone,
		)
		if err != nil && !errors.Is(err, users.ErrUserNotFound) {
			return nil, fmt.Errorf("load blocking user: %w", err)
		}

		if user != nil {
			apiUser, err := s.userExtractor.Extract(ctx, user, nil, userID, roles)
			if err != nil {
				return nil, fmt.Errorf("extract blocking user: %w", err)
			}

			blacklist.ByUser = apiUser
		}
	}

	return blacklist, nil
}
