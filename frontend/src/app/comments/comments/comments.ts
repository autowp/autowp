import type {OnInit, ResourceRef} from '@angular/core';
import type {CommentMessage, CommentMessagePage, CommentMessages, Pages, User} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {ViewportScroller} from '@angular/common';
import {
  afterRenderEffect,
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  inject,
  Injector,
  input,
} from '@angular/core';
import {rxResource, takeUntilDestroyed, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {CommentsType, GetMessagesRequest} from '@grpc/spec.pb';
import {AuthService} from '@services/auth-service';
import {JsonApi} from '@services/json-api';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber, validID} from '@utils/route-param';
import {errorMessage} from 'app/api-error';
import {CommentsApi} from 'app/comments/comments-api';
import {RemarkModule} from 'ngx-remark';
import {catchError, EMPTY, map, of, switchMap} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {CommentsForm} from '../form/comments-form';
import {CommentsList} from '../list/comments-list';
interface Discussion {
  anchorError?: string;
  authors: string;
  focused: boolean;
  latestTime: CommentMessage.AsProtobufJSON['createTime'] | undefined;
  messages: CommentMessage.AsProtobufJSON[];
  paginator?: null | Pages.AsProtobufJSON;
  throughMessageId: string | undefined;
}
@Component({
  selector: 'app-comments',
  imports: [ResourceStatus, RouterLink, CommentsList, Paginator, CommentsForm, RemarkModule],
  templateUrl: './comments.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Comments implements OnInit {
  readonly #jsonApi = inject(JsonApi);
  readonly #users = inject(UserService);
  readonly #router = inject(Router);
  protected readonly auth = inject(AuthService);
  readonly #destroyRef = inject(DestroyRef);
  readonly #query = toSignal(inject(ActivatedRoute).queryParamMap, {requireSync: true});
  readonly #fragment = toSignal(inject(ActivatedRoute).fragment);
  readonly #scroller = inject(ViewportScroller);
  readonly #comments = inject(CommentsApi);
  readonly #injector = inject(Injector);

  protected usersResource!: ResourceRef<Record<string, User.AsProtobufJSON> | undefined>;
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
  protected dataResource!: ResourceRef<Discussion | undefined>;

  protected readonly CommentsType = CommentsType;

  protected readonly parent = computed(() => {
    const id = this.#query().get('comment_parent');
    return id && validID(id) ? id : undefined;
  });
  protected readonly pageParam = computed(() => {
    if (this.parent()) return 'reply_page';
    return this.limit() ? 'page' : 'comment_page';
  });
  readonly #currentPage = computed(() =>
    this.pageParam() === 'page' ? (this.page() ?? 1) : pageNumber(this.#query().getAll(this.pageParam())),
  );
  readonly #anchor = computed(() => {
    const fragment = this.#fragment();
    return fragment?.startsWith('msg') && validID(fragment.slice(3)) ? fragment.slice(3) : undefined;
  });

  ngOnInit(): void {
    this.dataResource = rxResource({
      // Suffixed with typeID/itemID read once at construction time - this component is recreated
      // for a different item whenever its host re-renders the conditional block it sits behind
      // (e.g. a picture page's comments section, for a different picture); a static id would let
      // the new instance match a still-present TransferState entry from the previous item (while
      // Angular's whenStable() hasn't resolved yet) and seed itself with the wrong item's
      // comments. Separate signed-in hydration so view tracking and per-user fields are loaded.
      id: `comments-${this.#currentPage()}-${this.parent() ?? 0}-${this.#anchor() ?? 0}-${this.typeID()}-${this.itemID()}-${this.authenticated() ? 'auth' : 'guest'}-${this.auth.account() ?? ''}-${this.auth.roles()?.join('-') ?? ''}`,
      injector: this.#injector,
      params: () => {
        if (this.authenticated() === undefined) return undefined;
        return {
          authenticated: this.authenticated(),
          account: this.auth.account(),
          roles: this.auth.roles(),
          itemID: this.itemID(),
          limit: this.parent() ? 50 : (this.limit() ?? 50),
          page: this.#currentPage(),
          parent: this.parent(),
          anchor: this.#anchor(),
          typeID: this.typeID(),
        };
      },
      stream: ({params: {itemID, limit, page, typeID, parent, anchor}}): Observable<Discussion | undefined> => {
        if (!typeID || !itemID) {
          return of(undefined);
        }

        return this.load$(itemID, typeID, limit, page, parent).pipe(
          switchMap((response) => {
            const messages = response.items ?? [];
            const summary = threadSummary(messages, anchor);
            if (!anchor || summary.containsAnchor)
              return of({...summary, messages, paginator: response.paginator, focused: false});
            // A link may point outside the current page or below a truncated branch.
            return this.load$(itemID, typeID, 1, 1, undefined, anchor).pipe(
              map((target) => {
                const focused = target.items ?? [];
                return focused.length
                  ? {...threadSummary(focused), messages: focused, focused: true}
                  : {...summary, messages, paginator: response.paginator, focused: false};
              }),
              catchError((error: unknown) =>
                of({
                  ...summary,
                  messages,
                  paginator: response.paginator,
                  focused: false,
                  anchorError: errorMessage(error),
                }),
              ),
            );
          }),
        );
      },
    });
    this.usersResource = rxResource({
      injector: this.#injector,
      params: () => (this.dataResource.hasValue() ? this.dataResource.value().authors || undefined : undefined),
      stream: ({params}) => this.#users.getUserMap$(params.split(',')).pipe(map((users) => Object.fromEntries(users))),
    });
    afterRenderEffect(
      (onCleanup) => {
        if (!this.authenticated() || !this.dataResource.hasValue()) return;
        const itemId = this.itemID(),
          typeId = this.typeID();
        const {throughMessageId} = this.dataResource.value();
        if (!throughMessageId) return;
        const subscription = this.#comments
          .markRead(typeId, itemId, throughMessageId)
          .pipe(catchError(() => EMPTY))
          .subscribe();
        onCleanup(() => {
          subscription.unsubscribe();
        });
      },
      {injector: this.#injector},
    );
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

  protected onReply({id, parentId, deep}: {deep: number; id: string; parentId: string}) {
    if (deep >= 21) {
      void this.#router.navigate([], {
        queryParamsHandling: 'merge',
        queryParams: {comment_parent: parentId, reply_page: 1},
        fragment: 'msg' + id,
      });
      return;
    }
    const account = this.auth.account();
    this.#jsonApi
      .get<CommentMessage.AsProtobufJSON>(`comments/${encodeURIComponent(id)}`, {
        fields: {text: true, vote: true, userVote: true},
      })
      .pipe(
        takeUntilDestroyed(this.#destroyRef),
        catchError(() => of(null)),
      )
      .subscribe((reply) => {
        if (account !== this.auth.account() || !this.dataResource.hasValue()) return;
        const data = this.dataResource.value();
        if (!reply) {
          this.dataResource.reload();
          return;
        }
        if (
          reply.parentId !== parentId ||
          reply.itemId !== this.itemID() ||
          reply.typeId !== CommentsType[this.typeID()]
        )
          return;
        const messages = insertReply(data.messages, reply);
        if (messages === data.messages) return;
        const authors = new Set(data.authors.split(',').filter(Boolean));
        if (reply.authorId && reply.authorId !== '0') authors.add(reply.authorId);
        const newest = isLater(reply.createTime, data.latestTime);
        this.dataResource.set({
          ...data,
          messages,
          authors: [...authors].join(','),
          latestTime: newest ? reply.createTime : data.latestTime,
          throughMessageId: newest ? reply.id : data.throughMessageId,
        });
      });
  }

  protected onRemoved(topicDeleted: boolean) {
    if (topicDeleted) {
      void this.#router.navigate(['/forums']);
      return;
    }
    this.dataResource.reload();
  }

  protected onSent(id: string) {
    const limit = this.limit() ?? 50;
    const page = this.#currentPage();
    const account = this.auth.account();
    const itemID = this.itemID();
    const typeID = this.typeID();
    this.#jsonApi
      .getPublic<CommentMessagePage.AsProtobufJSON>(`comments/${encodeURIComponent(id)}/page`, {perPage: limit})
      .pipe(
        takeUntilDestroyed(this.#destroyRef),
        catchError(() => of(undefined)),
      )
      .subscribe((response) => {
        if (
          this.itemID() !== itemID ||
          this.typeID() !== typeID ||
          page !== this.#currentPage() ||
          this.parent() ||
          account !== this.auth.account()
        )
          return;
        if (!response) {
          this.dataResource.reload();
          return;
        }
        if (page !== response.page || this.#anchor()) {
          void this.#router.navigate([], {
            fragment: 'msg' + id,
            queryParams: {[this.pageParam()]: response.page},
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
    limit: number,
    page: number,
    parentId?: string,
    anchor?: string,
  ): Observable<CommentMessages.AsProtobufJSON> {
    return this.#jsonApi.get<CommentMessages.AsProtobufJSON>('comments', {
      fields: {replies: true, text: true, userVote: true, vote: true},
      itemId: itemID,
      limit,
      noParents: !parentId && !anchor,
      parentId,
      ids: anchor ? [anchor] : undefined,
      order: parentId ? GetMessagesRequest.Order.DATE_DESC : GetMessagesRequest.Order.DATE_ASC,
      page,
      typeId: typeID,
    });
  }
}

function threadSummary(messages: CommentMessage.AsProtobufJSON[], anchor?: string) {
  const authors = new Set<string>();
  const pending = [...messages];
  let containsAnchor = false;
  let newest: CommentMessage.AsProtobufJSON | undefined;
  for (const message of pending) {
    if (message.id === anchor) containsAnchor = true;
    if (message.authorId && message.authorId !== '0') authors.add(message.authorId);
    for (const reply of message.replies ?? []) pending.push(reply);
    if (isLater(message.createTime, newest?.createTime)) newest = message;
  }
  return {
    containsAnchor,
    authors: [...authors].join(','),
    latestTime: newest?.createTime,
    throughMessageId: newest?.id,
  };
}

function isLater(
  time: CommentMessage.AsProtobufJSON['createTime'] | undefined,
  previous: CommentMessage.AsProtobufJSON['createTime'] | undefined,
) {
  // ProtoJSON emits UTC timestamps with 0, 3, 6 or 9 fractional digits.
  // Removing the final Z preserves chronological order even within the same millisecond.
  return time && (!previous || time.slice(0, -1) > previous.slice(0, -1));
}

function insertReply(
  messages: CommentMessage.AsProtobufJSON[],
  reply: CommentMessage.AsProtobufJSON,
): CommentMessage.AsProtobufJSON[] {
  for (const [index, message] of messages.entries()) {
    const children = message.replies ?? [];
    let replies: CommentMessage.AsProtobufJSON[];
    if (message.id === reply.parentId) {
      if (children.some((child) => child.id === reply.id)) return messages;
      replies = [reply, ...children];
    } else {
      if (!children.length) continue;
      replies = insertReply(children, reply);
      if (replies === children) continue;
    }
    const result = [...messages];
    result[index] = {...message, replies};
    return result;
  }
  return messages;
}
