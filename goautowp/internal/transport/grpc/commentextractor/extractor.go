package commentextractor

import (
	"cmp"
	"context"
	"fmt"
	"slices"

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

type Extractor struct {
	repository         *comments.Repository
	picturesRepository *pictures.Repository
}

func New(repository *comments.Repository, picturesRepository *pictures.Repository) *Extractor {
	return &Extractor{repository: repository, picturesRepository: picturesRepository}
}

type commentMessageState struct {
	isNew    map[int64]bool
	routes   map[int64][]string
	statuses map[int64]schema.PictureStatus
	userVote map[int64]int32
}

func (s *Extractor) Extract(
	ctx context.Context, row *schema.CommentMessageRow, userID int64, roles []string, canViewIP bool,
	fields *pb.CommentMessageFields,
) (*pb.CommentMessage, error) {
	messages, err := s.ExtractRows(ctx, []*schema.CommentMessageRow{row}, userID, roles, canViewIP, fields)
	if err != nil {
		return nil, err
	}

	return messages[0], nil
}

func (s *Extractor) ExtractRows(
	ctx context.Context, rows []*schema.CommentMessageRow, userID int64, roles []string,
	canViewIP bool, fields *pb.CommentMessageFields,
) ([]*pb.CommentMessage, error) {
	roots := len(rows)
	if fields.GetReplies() {
		ids := make([]int64, roots)
		for i, row := range rows {
			ids[i] = row.ID
		}

		replies, err := s.repository.ReplyRows(
			ctx,
			ids,
			comments.Request{
				FetchMessage: fields.GetText() || fields.GetPreview(),
				FetchVote:    fields.GetVote(),
				FetchIP:      canViewIP,
			},
		)
		if err != nil {
			return nil, fmt.Errorf("load replies: %w", err)
		}

		rows = slices.Concat(rows, replies)
	}

	state, err := s.readState(ctx, rows, userID, roles, fields)
	if err != nil {
		return nil, err
	}

	msgs := make([]*pb.CommentMessage, len(rows))
	for i, row := range rows {
		msgs[i], err = state.message(row, roles, canViewIP, fields)
		if err != nil {
			return nil, err
		}
	}

	if fields.GetReplies() {
		attachReplies(msgs)

		for i, msg := range msgs {
			msg.HasMoreReplies = rows[i].RepliesCount > len(msg.GetReplies())
		}
	}

	return msgs[:roots], nil
}

func attachReplies(msgs []*pb.CommentMessage) {
	byID := make(map[int64]*pb.CommentMessage, len(msgs))
	for _, msg := range msgs {
		byID[msg.GetId()] = msg
	}

	children := make(map[int64][]*pb.CommentMessage)

	for _, msg := range msgs {
		parent := byID[msg.GetParentId()]
		if parent != nil && parent.GetTypeId() == msg.GetTypeId() && parent.GetItemId() == msg.GetItemId() {
			children[parent.GetId()] = append(children[parent.GetId()], msg)
		}
	}
	// A page may contain both a parent and one of its descendants.
	// Consume each branch once and ignore back edges in malformed threads.
	visiting := make(map[int64]bool)

	var attach func(*pb.CommentMessage)

	attach = func(msg *pb.CommentMessage) {
		id := msg.GetId()
		replies := children[id]
		delete(children, id)
		visiting[id] = true

		slices.SortFunc(replies, func(a, b *pb.CommentMessage) int {
			if diff := b.GetCreateTime().AsTime().Compare(a.GetCreateTime().AsTime()); diff != 0 {
				return diff
			}

			return cmp.Compare(b.GetId(), a.GetId())
		})

		for _, child := range replies {
			if !visiting[child.GetId()] && len(msg.GetReplies()) < comments.MaxReplies {
				attach(child)
				msg.Replies = append(msg.Replies, child)
			}
		}

		delete(visiting, id)
	}
	for _, msg := range msgs {
		attach(msg)
	}
}

func (s *Extractor) readState(
	ctx context.Context,
	rows []*schema.CommentMessageRow,
	userID int64,
	roles []string,
	fields *pb.CommentMessageFields,
) (*commentMessageState, error) {
	state := &commentMessageState{}

	var (
		visible         []*schema.CommentMessageRow
		pictureIDs, ids []int64
	)

	for _, row := range rows {
		if row.Deleted && !util.Contains(roles, users.RoleCommentsModer) {
			continue
		}

		visible = append(visible, row)

		ids = append(ids, row.ID)
		if row.TypeID == schema.CommentMessageTypeIDPictures {
			pictureIDs = append(pictureIDs, row.ItemID)
		}
	}

	var reads []func(context.Context) error
	if fields.GetIsNew() && userID > 0 {
		reads = append(reads, func(ctx context.Context) error {
			var err error

			state.isNew, err = s.repository.NewMessages(ctx, userID, rows)

			return errutil.Wrap(err, "commentextractor.ExtractRows: NewMessages")
		})
	}

	if fields.GetUserVote() && userID != 0 {
		reads = append(reads, func(ctx context.Context) error {
			var err error

			state.userVote, err = s.repository.UserVotes(ctx, userID, ids)

			return errutil.Wrap(err, "commentextractor.ExtractRows: UserVotes")
		})
	}

	if fields.GetRoute() {
		reads = append(reads, func(ctx context.Context) error {
			var err error

			state.routes, err = s.repository.MessageRoutes(ctx, visible)

			return errutil.Wrap(err, "resolve comment routes")
		})
	}

	if fields.GetStatus() && util.Contains(roles, users.RoleModer) && len(pictureIDs) > 0 {
		reads = append(reads, func(ctx context.Context) error {
			var err error

			state.statuses, err = s.picturesRepository.Statuses(ctx, pictureIDs)

			return errutil.Wrap(err, "load picture statuses")
		})
	}

	if err := extraction.Run(ctx, reads); err != nil {
		return nil, fmt.Errorf("extract comments: %w", err)
	}

	return state, nil
}

func (state *commentMessageState) message(
	row *schema.CommentMessageRow,
	roles []string,
	canViewIP bool,
	fields *pb.CommentMessageFields,
) (*pb.CommentMessage, error) {
	typeID, err := commentmapper.TypeToProto(row.TypeID)
	if err != nil {
		return nil, fmt.Errorf("commentextractor.message: TypeToProto: %w", err)
	}

	parentID := util.NullInt64ToScalar(row.ParentID)

	ma, err := commentmapper.ModeratorAttentionToProto(row.ModeratorAttention)
	if err != nil {
		return nil, fmt.Errorf("commentextractor.message: ModeratorAttentionToProto: %w", err)
	}

	authorID := util.NullInt64ToScalar(row.AuthorID)

	content := &pb.CommentMessage{}

	if !row.Deleted || util.Contains(roles, users.RoleCommentsModer) {
		content.Route = state.routes[row.ID]

		content.UserVote = state.userVote[row.ID]
		if row.TypeID == schema.CommentMessageTypeIDPictures {
			if status, ok := state.statuses[row.ItemID]; ok {
				content.PictureStatus = picturemapper.StatusToProto(status)
			}
		}

		if fields.GetText() {
			content.Text = row.Message
		}

		if fields.GetVote() {
			content.Vote = row.Vote
		}

		if fields.GetPreview() {
			content.Preview = util.GetTextPreview(
				row.Message,
				util.TextPreviewOptions{Maxlines: 1, Maxlength: comments.CommentMessagePreviewLength},
			)
		}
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
	if row.Deleted && row.DeleteDate.Valid && util.Contains(roles, users.RoleCommentsModer) {
		content.DeletedAt = timestamppb.New(row.DeleteDate.Time)
	}

	content.ModeratorAttention = ma
	content.IsNew = state.isNew[row.ID]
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
