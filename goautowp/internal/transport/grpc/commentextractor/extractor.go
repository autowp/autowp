package commentextractor

import (
	"context"
	"fmt"

	"github.com/autowp/goautowp/api/pb"
	"github.com/autowp/goautowp/internal/comments"
	"github.com/autowp/goautowp/internal/errutil"
	"github.com/autowp/goautowp/internal/pictures"
	"github.com/autowp/goautowp/internal/schema"
	"github.com/autowp/goautowp/internal/transport/extraction"
	"github.com/autowp/goautowp/internal/transport/grpc/commentmapper"
	"github.com/autowp/goautowp/internal/transport/grpc/picturemapper"
	"github.com/autowp/goautowp/internal/users"
	"github.com/autowp/goautowp/internal/util"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const maxReplies = 500

type Extractor struct {
	repository         *comments.Repository
	picturesRepository *pictures.Repository
}

func New(repository *comments.Repository, picturesRepository *pictures.Repository) *Extractor {
	return &Extractor{repository: repository, picturesRepository: picturesRepository}
}

type commentMessageState struct {
	isNew    map[int64]bool
	userVote map[int64]int32
}

func (s *Extractor) Extract(
	ctx context.Context, row *schema.CommentMessageRow, userID int64, roles []string, canViewIP bool,
	fields *pb.CommentMessageFields,
) (*pb.CommentMessage, error) {
	return s.extractWithState(ctx, row, userID, roles, canViewIP, fields, nil)
}

func (s *Extractor) ExtractRows(
	ctx context.Context, rows []*schema.CommentMessageRow, userID int64, roles []string,
	canViewIP bool, fields *pb.CommentMessageFields,
) ([]*pb.CommentMessage, error) {
	state := &commentMessageState{}

	var reads []func(context.Context) error
	if fields.GetIsNew() && userID > 0 {
		reads = append(reads, func(ctx context.Context) error {
			var err error

			state.isNew, err = s.repository.NewMessages(ctx, userID, rows)

			return errutil.Wrap(err, "commentextractor.ExtractRows: NewMessages")
		})
	}

	if fields.GetUserVote() && userID != 0 {
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			if !row.Deleted || util.Contains(roles, users.RoleCommentsModer) {
				ids = append(ids, row.ID)
			}
		}

		reads = append(reads, func(ctx context.Context) error {
			var err error

			state.userVote, err = s.repository.UserVotes(ctx, userID, ids)

			return errutil.Wrap(err, "commentextractor.ExtractRows: UserVotes")
		})
	}

	if err := extraction.Run(ctx, reads); err != nil {
		return nil, fmt.Errorf("commentextractor.ExtractRows: %w", err)
	}

	msgs := make([]*pb.CommentMessage, len(rows))

	lookups := make([]func(context.Context) error, 0, len(rows))
	for index, row := range rows {
		lookups = append(lookups, func(ctx context.Context) error {
			msg, err := s.extractWithState(ctx, row,
				userID, roles, canViewIP, fields, state)
			if err != nil {
				return err
			}

			msgs[index] = msg

			return nil
		})
	}

	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, fmt.Errorf("commentextractor.ExtractRows: %w", err)
	}

	return msgs, nil
}

func (s *Extractor) extractWithState(
	ctx context.Context, row *schema.CommentMessageRow, userID int64, roles []string, canViewIP bool,
	fields *pb.CommentMessageFields, state *commentMessageState,
) (*pb.CommentMessage, error) {
	canRemove := util.Contains(roles, users.RoleCommentsModer)
	isModer := util.Contains(roles, users.RoleModer)

	typeID, err := commentmapper.TypeToProto(row.TypeID)
	if err != nil {
		return nil, fmt.Errorf("commentextractor.extractWithState: TypeToProto: %w", err)
	}

	parentID := row.ParentID.Int64
	if !row.ParentID.Valid {
		parentID = 0
	}

	ma, err := commentmapper.ModeratorAttentionToProto(row.ModeratorAttention)
	if err != nil {
		return nil, fmt.Errorf("commentextractor.extractWithState: ModeratorAttentionToProto: %w", err)
	}

	var lookups []func(context.Context) error

	isNew := false

	if state != nil && state.isNew != nil {
		isNew = state.isNew[row.ID]
	} else if fields.GetIsNew() && userID > 0 {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			isNew, err = s.repository.IsNewMessage(ctx, row.TypeID, row.ItemID, row.CreatedAt, userID)

			return errutil.Wrap(err, "commentextractor.extractWithState: IsNewMessage")
		})
	}

	authorID := row.AuthorID.Int64
	if !row.AuthorID.Valid {
		authorID = 0
	}

	content := &pb.CommentMessage{}

	if canRemove || !row.Deleted {
		lookups = s.appendContentLookups(lookups, content, row, fields, userID, state)
		if fields.GetReplies() {
			lookups = append(lookups, func(ctx context.Context) error {
				var err error

				content.Replies, err = s.messageReplies(ctx, row, fields, canViewIP, userID, roles)

				return err
			})
		}

		if fields.GetStatus() && isModer && row.TypeID == schema.CommentMessageTypeIDPictures {
			lookups = append(lookups, func(ctx context.Context) error {
				ps, err := s.picturesRepository.Status(ctx, row.ItemID)
				if err != nil {
					return fmt.Errorf("commentextractor.extractWithState: Status: %w", err)
				}

				content.PictureStatus = picturemapper.StatusToProto(ps)

				return nil
			})
		}
	}

	// Reuse the bounded lookup runner. Recursive replies inherit its context
	// marker and execute their reads inline, so depth cannot multiply concurrency.
	if err := extraction.Run(ctx, lookups); err != nil {
		return nil, fmt.Errorf("commentextractor.extractWithState: %w", err)
	}

	ip := visibleCommentIP(row, canViewIP)

	var updateTime *timestamppb.Timestamp
	if row.UpdatedAt.Valid {
		updateTime = timestamppb.New(row.UpdatedAt.Time)
	}

	content.Id = row.ID
	content.TypeId = typeID
	content.ItemId = row.ItemID
	content.ParentId = parentID
	content.CreateTime = timestamppb.New(row.CreatedAt)
	content.UpdateTime = updateTime
	content.Deleted = row.Deleted
	content.ModeratorAttention = ma
	content.IsNew = isNew
	content.AuthorId = authorID
	content.IpAddress = ip

	return content, nil
}

func visibleCommentIP(row *schema.CommentMessageRow, canViewIP bool) string {
	ip := ""
	if canViewIP && row.IP.IsValid() {
		ip = row.IP.Addr().Unmap().String()
	}

	return ip
}

func (s *Extractor) appendContentLookups(
	lookups []func(context.Context) error,
	content *pb.CommentMessage,
	row *schema.CommentMessageRow,
	fields *pb.CommentMessageFields,
	userID int64,
	state *commentMessageState,
) []func(context.Context) error {
	if fields.GetPreview() {
		content.Preview = util.GetTextPreview(row.Message, util.TextPreviewOptions{
			Maxlines:  1,
			Maxlength: comments.CommentMessagePreviewLength,
		})
	}

	if fields.GetRoute() {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			content.Route, err = s.repository.MessageRowRoute(ctx, row.TypeID, row.ItemID, row.ID)
			if err != nil {
				return fmt.Errorf("resolve comment route: %w", err)
			}

			return nil
		})
	}

	if fields.GetText() {
		content.Text = row.Message
	}

	if fields.GetVote() {
		content.Vote = row.Vote
	}

	if state != nil && state.userVote != nil {
		content.UserVote = state.userVote[row.ID]
	} else if fields.GetUserVote() && userID != 0 {
		lookups = append(lookups, func(ctx context.Context) error {
			var err error

			content.UserVote, err = s.repository.UserVote(ctx, userID, row.ID)
			if err != nil {
				return fmt.Errorf("load comment vote: %w", err)
			}

			return nil
		})
	}

	return lookups
}

func (s *Extractor) messageReplies(
	ctx context.Context,
	row *schema.CommentMessageRow,
	fields *pb.CommentMessageFields,
	canViewIP bool,
	userID int64,
	roles []string,
) ([]*pb.CommentMessage, error) {
	rows, _, err := s.repository.Messages(ctx, comments.Request{
		ItemID:       row.ItemID,
		TypeID:       row.TypeID,
		ParentID:     row.ID,
		PerPage:      maxReplies,
		OrderBy:      comments.OrderByDateDesc,
		FetchMessage: fields.GetPreview() || fields.GetText(),
		FetchVote:    fields.GetVote(),
		FetchIP:      canViewIP,
	})
	if err != nil {
		return nil, fmt.Errorf("load replies: %w", err)
	}

	replies := make([]*pb.CommentMessage, 0)

	for _, row := range rows {
		msg, err := s.Extract(
			ctx,
			row,
			userID,
			roles,
			canViewIP,
			fields,
		)
		if err != nil {
			return nil, err
		}

		replies = append(replies, msg)
	}

	return replies, nil
}
