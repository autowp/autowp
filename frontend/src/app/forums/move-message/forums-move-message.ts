import type {OnInit} from '@angular/core';

import {ChangeDetectionStrategy, Component, DestroyRef, effect, inject, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {CommentsMoveCommentRequest, CommentsType, GetMessagePageRequest, ListTopicsRequest} from '@grpc/spec.pb';
import {CommentsClient, ForumsClient} from '@grpc/spec.pbsc';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {catchError, firstValueFrom, map, of} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {ToastsService} from '../../toasts/toasts.service';
import {MESSAGES_PER_PAGE} from '../forums.module';
import {forumId, moveThemes} from '../move-themes';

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
  protected readonly pending = signal(false);
  protected readonly selection = toSignal(
    this.#route.queryParamMap.pipe(
      map((params) => {
        const page = Number(params.get('page'));
        return {
          messageId: forumId(params.get('message_id')),
          themeId: forumId(params.get('theme_id')),
          page: Number.isInteger(page) && page > 0 && page <= 2147483647 ? page : 1,
        };
      }),
    ),
    {requireSync: true},
  );
  protected readonly themes = moveThemes(() => !this.selection().themeId);
  protected readonly topics = rxResource({
    params: () => {
      const {themeId, page} = this.selection();
      return themeId ? {themeId, page} : undefined;
    },
    stream: ({params}) => this.#grpc.listTopics(new ListTopicsRequest({...params, brief: true, openOnly: true})),
  });
  constructor() {
    effect(() => {
      if (!this.selection().messageId) this.#notFound.report();
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.FORUM_MOVE});
  }

  protected async selectTopic(messageId: string, itemId: string) {
    if (this.pending()) return;
    this.pending.set(true);
    const selection = this.selection();
    try {
      await firstValueFrom(
        this.#commentsClient.moveComment(
          new CommentsMoveCommentRequest({commentId: messageId, itemId, typeId: CommentsType.FORUMS_TYPE_ID}),
        ),
      );
    } catch (error) {
      this.#toastService.handleError(error);
      this.pending.set(false);
      return;
    }

    // The move is committed. A failed page lookup must not prompt another move.
    const location = await firstValueFrom(
      this.#commentsClient
        .getMessagePage(new GetMessagePageRequest({messageId, perPage: MESSAGES_PER_PAGE}))
        .pipe(catchError(() => of(null))),
    );
    if (!this.#destroyRef.destroyed && this.selection() === selection) {
      await this.#router.navigate(['/forums/topic', itemId], {queryParams: {page: location?.page}});
    }
    this.pending.set(false);
  }
}
