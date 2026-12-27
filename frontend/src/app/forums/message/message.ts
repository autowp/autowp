import type {CommentMessagePage} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router} from '@angular/router';
import {CommentsType} from '@grpc/spec.pb';
import {JsonApi} from '@services/json-api';
import {NotFoundService} from '@services/not-found';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {isNotFoundError, notFoundError} from 'app/api-error';
import {map} from 'rxjs';

import {MESSAGES_PER_PAGE} from '../forums.module';
import {forumId} from '../move-themes';

@Component({
  selector: 'app-forums-message',
  imports: [ResourceStatus],
  templateUrl: './message.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Message {
  readonly #jsonApi = inject(JsonApi);
  readonly #router = inject(Router);
  readonly #notFound = inject(NotFoundService);
  readonly #messageID = toSignal(
    inject(ActivatedRoute).paramMap.pipe(map((params) => forumId(params.get('message_id')))),
    {requireSync: true},
  );
  protected readonly location = rxResource({
    params: () => ({messageId: this.#messageID()}),
    stream: ({params: {messageId}}) =>
      messageId
        ? this.#jsonApi.getPublic<CommentMessagePage.AsProtobufJSON>(`comments/${encodeURIComponent(messageId)}/page`, {
            perPage: MESSAGES_PER_PAGE,
          })
        : notFoundError(),
  });

  constructor() {
    effect(() => {
      if (isNotFoundError(this.location.error())) {
        this.#notFound.report();
        return;
      }
      if (!this.location.hasValue()) return;
      const message = this.location.value();
      if (message.typeId !== CommentsType[CommentsType.FORUMS_TYPE_ID]) {
        this.#notFound.report();
        return;
      }
      void this.#router.navigate(['/forums/topic', message.itemId], {
        fragment: 'msg' + (this.#messageID() ?? ''),
        queryParams: {page: message.page},
        replaceUrl: true,
      });
    });
  }
}
