import {CommentMessage, CommentsType, ModeratorAttention, PictureStatus} from '@grpc/spec.pb';
import {Timestamp} from '@ngx-grpc/well-known-types';

// The edit precondition compares the full timestamp, including the fraction below one millisecond.
function timestamp(value: null | string): Timestamp | undefined {
  if (!value) return undefined;
  const seconds = Math.floor(Date.parse(value) / 1000);
  const fraction = /\.(\d+)/.exec(value)?.[1] ?? '';
  return new Timestamp({seconds: String(seconds), nanos: Number(fraction.padEnd(9, '0'))});
}

// The discussion tree still uses gRPC-Web for listing, editing and creating replies.
export function commentFromJson(value: CommentMessage.AsProtobufJSON): CommentMessage {
  return new CommentMessage({
    ...value,
    createTime: timestamp(value.createTime),
    updateTime: timestamp(value.updateTime),
    deletedAt: timestamp(value.deletedAt),
    typeId: CommentsType[value.typeId as keyof typeof CommentsType],
    moderatorAttention: ModeratorAttention[value.moderatorAttention as keyof typeof ModeratorAttention],
    pictureStatus: PictureStatus[value.pictureStatus as keyof typeof PictureStatus],
    replies: value.replies?.map(commentFromJson),
  });
}
