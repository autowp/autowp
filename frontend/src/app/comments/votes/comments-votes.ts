import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {CommentVote, GetCommentVotesRequest} from '@grpc/spec.pb';
import {CommentsClient} from '@grpc/spec.pbsc';
import {NgbActiveModal} from '@ng-bootstrap/ng-bootstrap';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {map} from 'rxjs';

import {UserLink} from '../../user/user/user-link';

@Component({
  selector: 'app-comments-votes',
  imports: [ResourceStatus, UserLink],
  templateUrl: './comments-votes.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CommentsVotes {
  protected readonly activeModal = inject(NgbActiveModal);

  readonly #commentsGrpc = inject(CommentsClient);

  readonly messageID = input.required<string>();
  protected readonly votesResource = rxResource({
    params: () => this.messageID(),
    stream: ({params}) =>
      this.#commentsGrpc.getCommentVotes(new GetCommentVotesRequest({commentId: params})).pipe(
        map((votes) => ({
          negative: (votes.items ?? []).filter((v) => v.value === CommentVote.VoteValue.NEGATIVE),
          positive: (votes.items ?? []).filter((v) => v.value === CommentVote.VoteValue.POSITIVE),
        })),
      ),
  });
}
