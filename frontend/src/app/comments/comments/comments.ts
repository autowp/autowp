import type {OnInit, ResourceRef} from '@angular/core';
import type {CommentMessage, CommentMessages, Pages, User} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {ViewportScroller} from '@angular/common';
import {
  afterRenderEffect,
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  inject,
  Injector,
  input,
} from '@angular/core';
import {rxResource, takeUntilDestroyed, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router} from '@angular/router';
import {
  CommentMessageFields,
  CommentsType,
  CommentsViewRequest,
  GetMessagePageRequest,
  GetMessagesRequest,
} from '@grpc/spec.pb';
import {CommentsClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {UserService} from '@services/user';
import {errorMessage} from 'app/grpc';
import {RemarkModule} from 'ngx-remark';
import {catchError, concat, defer, EMPTY, ignoreElements, map, of, switchMap} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {CommentsForm} from '../form/comments-form';
import {CommentsList} from '../list/comments-list';
@Component({
  selector: 'app-comments',
  imports: [CommentsList, Paginator, CommentsForm, RemarkModule],
  templateUrl: './comments.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Comments implements OnInit {
  readonly #users = inject(UserService);
  readonly #router = inject(Router);
  protected readonly auth = inject(AuthService);
  readonly #destroyRef = inject(DestroyRef);
  readonly #fragment = toSignal(inject(ActivatedRoute).fragment);
  readonly #scroller = inject(ViewportScroller);
  readonly #commentsGrpc = inject(CommentsClient);
  readonly #injector = inject(Injector);

  protected usersResource!: ResourceRef<Record<string, User> | undefined>;
  readonly closed = input(false);
  readonly itemID = input.required<string>();
  readonly typeID = input.required<CommentsType>();
  readonly limit = input<null | number>();
  readonly page = input<number>();

  protected readonly authenticated = this.auth.authenticated;

  // Chained off the input/auth signals directly rather than raw Observables with debounceTime(10)
  // on four separate sources feeding a combineLatest (the previous shape here). Angular's SSR
  // whenStable() (used by platform-server's renderApplication) resolves once PendingTasksInternal
  // is empty. With the zone-based change detection this app still runs (provideZoneChangeDetection
  // in main.server.ts), ZoneStablePendingTask bridges zone instability into that and holds its
  // task while any macrotask is pending, so a setTimeout-based delay before this chain's first
  // HTTP call does still hold the render today — but that bridge is the only thing holding it, and
  // it goes away with the zone: under zoneless CD nothing would track that gap, and every comment
  // section on the site could go missing from SSR output if some other resource happened to
  // resolve during the window. resource() registers its pending task through Angular's reactive
  // graph in both modes, so there's no such window either way.
  //
  // Constructed in ngOnInit() (with an explicit injector) rather than as a field initializer:
  // itemID/typeID are *required* inputs, unreadable until Angular has bound them, which happens
  // after construction but before ngOnInit.
  protected dataResource!: ResourceRef<
    undefined | {authors: string; messages: CommentMessage[]; paginator?: Pages | undefined}
  >;

  protected readonly CommentsType = CommentsType;

  protected readonly errorMessage = errorMessage;

  ngOnInit(): void {
    this.dataResource = rxResource({
      // Suffixed with typeID/itemID read once at construction time - this component is recreated
      // for a different item whenever its host re-renders the conditional block it sits behind
      // (e.g. a picture page's comments section, for a different picture); a static id would let
      // the new instance match a still-present TransferState entry from the previous item (while
      // Angular's whenStable() hasn't resolved yet) and seed itself with the wrong item's
      // comments. Separate signed-in hydration so view tracking and per-user fields are loaded.
      id: `comments-${this.typeID()}-${this.itemID()}-${this.authenticated() ? 'auth' : 'guest'}-${this.auth.account() ?? ''}-${this.auth.roles()?.join('-') ?? ''}`,
      injector: this.#injector,
      params: () => {
        if (this.authenticated() === undefined) return undefined;
        return {
          authenticated: this.authenticated(),
          account: this.auth.account(),
          roles: this.auth.roles(),
          itemID: this.itemID(),
          limit: this.limit(),
          page: this.page(),
          typeID: this.typeID(),
        };
      },
      stream: ({
        params: {authenticated, itemID, limit, page, typeID},
      }): Observable<undefined | {authors: string; messages: CommentMessage[]; paginator?: Pages | undefined}> => {
        if (!typeID || !itemID) {
          return of(undefined);
        }

        return this.load$(itemID, typeID, limit, page).pipe(
          switchMap((response) => {
            const messages = response.items ?? [];
            const {authors, throughMessageId} = threadSummary(messages);
            const data = of({authors, messages, paginator: response.paginator});
            if (!authenticated || !throughMessageId) return data;

            return concat(
              data,
              defer(() =>
                this.#commentsGrpc.view(new CommentsViewRequest({itemId: itemID, typeId: typeID, throughMessageId})),
              ).pipe(
                ignoreElements(),
                catchError(() => EMPTY),
              ),
            );
          }),
        );
      },
    });
    this.usersResource = rxResource({
      injector: this.#injector,
      params: () => (this.dataResource.hasValue() ? this.dataResource.value().authors || undefined : undefined),
      stream: ({params}) =>
        this.#users.getUserMap$(params.split(',')).pipe(
          map((users) => Object.fromEntries(users)),
          catchError(() => of({})),
        ),
    });
    afterRenderEffect(
      () => {
        const fragment = this.#fragment();
        if (fragment?.startsWith('msg') && this.dataResource.hasValue() && this.dataResource.value().messages.length) {
          this.#scroller.scrollToAnchor(fragment);
        }
      },
      {injector: this.#injector},
    );
  }

  protected onSent(id: string) {
    const limit = this.limit();
    const itemID = this.itemID();
    const typeID = this.typeID();
    if (!limit) {
      this.dataResource.reload();
      return;
    }

    this.#commentsGrpc
      .getMessagePage(new GetMessagePageRequest({messageId: id, perPage: limit}))
      .pipe(
        takeUntilDestroyed(this.#destroyRef),
        catchError(() => of(undefined)),
      )
      .subscribe((response) => {
        if (this.itemID() !== itemID || this.typeID() !== typeID) return;
        if (!response) {
          this.dataResource.reload();
          return;
        }
        if (this.page() !== response.page) {
          void this.#router.navigate([], {
            fragment: 'msg' + id,
            queryParams: {page: response.page},
            queryParamsHandling: 'merge',
          });
        } else {
          this.dataResource.reload();
        }
      });
  }

  protected load$(
    itemID: string,
    typeID: CommentsType,
    limit: null | number | undefined,
    page: null | number | undefined,
  ): Observable<CommentMessages> {
    return this.#commentsGrpc.getMessages(
      new GetMessagesRequest({
        fields: new CommentMessageFields({
          replies: true,
          text: true,
          userVote: true,
          vote: true,
        }),
        itemId: itemID,
        limit: limit ?? undefined,
        noParents: true,
        order: GetMessagesRequest.Order.DATE_ASC,
        page: page ?? undefined,
        typeId: typeID,
      }),
    );
  }
}

function threadSummary(messages: CommentMessage[]) {
  const authors = new Set<string>();
  const pending = [...messages];
  let newest: CommentMessage | undefined;
  for (const message of pending) {
    if (message.authorId && message.authorId !== '0') authors.add(message.authorId);
    for (const reply of message.replies ?? []) pending.push(reply);
    const time = message.createTime;
    const previous = newest?.createTime;
    if (
      time &&
      (!previous ||
        Number(time.seconds) > Number(previous.seconds) ||
        (time.seconds === previous.seconds && time.nanos > previous.nanos))
    ) {
      newest = message;
    }
  }
  return {authors: [...authors].join(','), throughMessageId: newest?.id};
}
