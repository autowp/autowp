import type {OnInit} from '@angular/core';

import {ChangeDetectionStrategy, Component, DestroyRef, effect, inject, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {CommentsMoveCommentRequest, CommentsType, ListTopicsRequest} from '@grpc/spec.pb';
import {CommentsClient, ForumsClient} from '@grpc/spec.pbsc';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {hasGrpcStatus} from 'app/grpc';
import {StatusCode} from 'grpc-web-client/statuscode';
import {firstValueFrom, map} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {ToastsService} from '../../toasts/toasts.service';
import {forumId, moveSession, moveThemes} from '../move-themes';

@Component({
  selector: 'app-forums-move-message',
  imports: [Paginator, ResourceStatus, RouterLink],
  templateUrl: './forums-move-message.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ForumsMoveMessage implements OnInit {
  readonly #commentsClient = inject(CommentsClient);
  readonly #destroyRef = inject(DestroyRef);
  readonly #router = inject(Router);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #grpc = inject(ForumsClient);

  readonly #notFound = inject(NotFoundService);
  protected readonly session = moveSession();
  protected readonly pending = signal(false);
  protected readonly selection = toSignal(
    this.#route.queryParamMap.pipe(
      map((params) => {
        const page = pageNumber(params.getAll('page'));
        return {
          source: forumId(params.get('source_topic_id')),
          messageId: forumId(params.get('message_id')),
          themeId: forumId(params.get('theme_id')),
          page,
        };
      }),
    ),
    {requireSync: true},
  );
  protected readonly themes = moveThemes(() => !!this.session() && !this.selection().themeId);
  protected readonly topics = rxResource({
    params: () => {
      const {themeId, page} = this.selection();
      return this.session() && themeId ? {themeId, page, account: this.session()} : undefined;
    },
    stream: ({params: {themeId, page}}) =>
      this.#grpc.listTopics(new ListTopicsRequest({themeId, page, brief: true, openOnly: true})),
  });
  constructor() {
    effect(() => {
      if (!this.selection().messageId || !this.selection().source) this.#notFound.report();
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.FORUM_MOVE});
  }

  protected async selectTopic(messageId: string, itemId: string) {
    const account = this.session();
    if (!account || this.pending()) return;

    const selection = this.selection();
    if (!selection.source) return;
    this.pending.set(true);
    try {
      await firstValueFrom(
        this.#commentsClient.moveComment(
          new CommentsMoveCommentRequest({
            expectedTopicId: selection.source,
            commentId: messageId,
            itemId,
            typeId: CommentsType.FORUMS_TYPE_ID,
          }),
        ),
      );
    } catch (error) {
      this.#toastService.handleError(error);
      if (!hasGrpcStatus(error, StatusCode.ABORTED)) {
        this.pending.set(false);
        return;
      }
    }

    if (account === this.session() && !this.#destroyRef.destroyed && this.selection() === selection) {
      await this.#router.navigate(['/forums/message', messageId], {replaceUrl: true});
    }
    this.pending.set(false);
  }
}
