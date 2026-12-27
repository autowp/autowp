import type {CommentVoteItems} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {CommentVote} from '@grpc/spec.pb';
import {NgbActiveModal} from '@ng-bootstrap/ng-bootstrap';
import {JsonApi} from '@services/json-api';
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
  readonly #jsonApi = inject(JsonApi);
  protected readonly activeModal = inject(NgbActiveModal);

  readonly messageID = input.required<string>();
  protected readonly votesResource = rxResource({
    params: () => this.messageID(),
    stream: ({params}) =>
      this.#jsonApi.get<CommentVoteItems.AsProtobufJSON>(`comments/${encodeURIComponent(params)}/votes`).pipe(
        map((votes) => ({
          negative: (votes.items ?? []).filter(
            (v) => v.value === CommentVote.VoteValue[CommentVote.VoteValue.NEGATIVE],
          ),
          positive: (votes.items ?? []).filter(
            (v) => v.value === CommentVote.VoteValue[CommentVote.VoteValue.POSITIVE],
          ),
        })),
      ),
  });
}
