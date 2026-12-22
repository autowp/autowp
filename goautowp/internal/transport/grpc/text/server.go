package text

import (
	"context"
	"errors"

	"github.com/autowp/goautowp/api/pb"
	authn "github.com/autowp/goautowp/internal/auth"
	"github.com/autowp/goautowp/internal/textstorage"
	"github.com/autowp/goautowp/internal/transport/grpc/grpcerrors"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Server struct {
	pb.UnimplementedTextServer

	auth       *authn.Service
	repository *textstorage.Repository
}

func NewServer(auth *authn.Service, repository *textstorage.Repository) *Server {
	return &Server{auth: auth, repository: repository}
}

func (s *Server) GetText(ctx context.Context, in *pb.GetTextRequest) (*pb.GetTextResponse, error) {
	userCtx, err := s.auth.ValidateGRPC(ctx)
	if err != nil {
		return nil, grpcerrors.Authentication(err)
	}

	lastRevision, err := s.repository.LatestRevision(ctx, in.GetId())
	if err != nil {
		return nil, textError(err)
	}

	currentRevision := in.GetRevision()
	if currentRevision == 0 {
		currentRevision = lastRevision
	}

	if currentRevision < 1 || currentRevision > lastRevision {
		return nil, status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	isModer := util.Contains(userCtx.Roles, users.RoleModer)
	if currentRevision != lastRevision && !isModer {
		return nil, status.Error(codes.PermissionDenied, grpcerrors.PermissionDeniedMessage)
	}

	current, err := s.repository.Revision(ctx, in.GetId(), currentRevision)
	if err != nil {
		return nil, textError(err)
	}

	result := &pb.GetTextResponse{
		Current: &pb.TextRevision{Text: current.Text, Revision: currentRevision, UserId: current.UserID},
	}
	if !isModer {
		return result, nil
	}

	if currentRevision > 1 {
		previous, err := s.repository.Revision(ctx, in.GetId(), currentRevision-1)
		if err != nil {
			return nil, textError(err)
		}

		result.Prev = &pb.TextRevision{Text: previous.Text, Revision: currentRevision - 1, UserId: previous.UserID}
	}

	if currentRevision < lastRevision {
		result.Next = &pb.TextRevision{Revision: currentRevision + 1}
	}

	return result, nil
}

func textError(err error) error {
	if errors.Is(err, textstorage.ErrTextNotFound) || errors.Is(err, textstorage.ErrRevisionNotFound) {
		return status.Error(codes.NotFound, grpcerrors.NotFoundMessage)
	}

	return status.Error(codes.Internal, err.Error())
}
