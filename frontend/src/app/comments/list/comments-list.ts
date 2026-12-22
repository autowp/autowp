import type {OnInit, ResourceRef} from '@angular/core';
import type {FieldTree} from '@angular/forms/signals';
import type {CommentsType, User} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {DatePipe} from '@angular/common';
import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  computed,
  effect,
  inject,
  Injector,
  input,
  output,
  signal,
} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {disabled, form, FormField, submit, validate} from '@angular/forms/signals';
import {RouterLink} from '@angular/router';
import {
  CommentMessage,
  CommentsSetDeletedRequest,
  CommentsVoteCommentRequest,
  ContentReportEntityType,
  ModeratorAttention,
  UpdateCommentRequest,
} from '@grpc/spec.pb';
import {CommentsClient} from '@grpc/spec.pbsc';
import {NgbModal, NgbTooltip} from '@ng-bootstrap/ng-bootstrap';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {AuthService, Role} from '@services/auth-service';
import {UserService} from '@services/user';
import {getModalComponentRef} from '@utils/modal-component-ref';
import {TimeAgoPipe} from '@utils/time-ago.pipe';
import {timestampToDate} from '@utils/timestamp';
import {UserText} from '@utils/user-text/user-text';
import {catchError, firstValueFrom, map, of} from 'rxjs';

import {ReportButton} from '../../report/report-button';
import {ToastsService} from '../../toasts/toasts.service';
import {UserLink} from '../../user/user/user-link';
import {CommentsForm} from '../form/comments-form';
import {validateComment} from '../validate-comment';
import {CommentsVotes} from '../votes/comments-votes';
export interface CommentInList extends CommentMessage {
  resolve?: boolean;
  showReply?: boolean;
}

@Component({
  selector: 'app-comments-list',
  imports: [NgbTooltip, UserLink, RouterLink, UserText, CommentsForm, DatePipe, TimeAgoPipe, FormField, ReportButton],
  templateUrl: './comments-list.html',
  styleUrl: './comments-list.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CommentsList implements OnInit {
  protected readonly auth = inject(AuthService);
  readonly #modalService = inject(NgbModal);
  readonly #toastService = inject(ToastsService);
  readonly #commentsGrpc = inject(CommentsClient);
  readonly #userService = inject(UserService);
  readonly #injector = inject(Injector);
  readonly #cdr = inject(ChangeDetectorRef);

  readonly closed = input(false);
  readonly itemID = input.required<string>();
  readonly typeID = input.required<CommentsType>();
  readonly messages = input.required<CommentInList[]>();
  readonly deep = input.required<number>();

  readonly sent = output<string>();

  protected readonly currentUser = this.auth.user;

  // Chained off the messages input signal directly rather than a raw Observable stored on an
  // object and subscribed lazily by the template via `| async` (the previous shape here): that
  // pattern races Angular's SSR whenStable() check the same way the Articles list author lookup
  // did. resource() registers its pending task through Angular's reactive graph instead.
  //
  // Constructed in ngOnInit() (with an explicit injector) rather than as a field initializer:
  // itemID/typeID are *required* inputs, unreadable until Angular has bound them, which happens
  // after construction but before ngOnInit.
  protected usersResource!: ResourceRef<Record<string, User> | undefined>;

  protected readonly editForms = signal(new Map<string, FieldTree<string>>());

  protected readonly changing = signal<ReadonlySet<string>>(new Set());
  protected readonly rows = computed(() => {
    const usersById = this.usersResource.value() ?? {};
    const currentUser = this.currentUser();
    const editForms = this.editForms();

    return this.messages().map((message) => ({
      // Author acting on their own comment: edit and delete, but not once it is deleted or a
      // moderator has flagged it (the backend rejects those too).
      changing: this.changing().has(message.id),
      canManageOwn:
        currentUser?.id === message.authorId &&
        !message.deleted &&
        message.moderatorAttention !== ModeratorAttention.REQUIRED,
      canVote: !!(currentUser && currentUser.id !== message.authorId),
      // Computed here (from seconds/nanos) rather than via message.createTime.toDate() in the
      // template: after this component is recreated from a TransferState-seeded resource on
      // hydration, `message` is a plain JSON-shaped object, not a real CommentMessage class
      // instance, so createTime has no .toDate() method even though it still has seconds/nanos.
      createdDate: timestampToDate(message.createTime),
      editForm: editForms.get(message.id),
      message,
      updatedDate: timestampToDate(message.updateTime),
      user: usersById[message.authorId] ?? null,
    }));
  });

  protected readonly canRemoveComments = this.auth.hasRole(Role.COMMENTS_MODER);
  protected readonly canMoveMessage = this.auth.hasRole(Role.FORUMS_MODER);
  protected readonly isModer = this.auth.hasRole(Role.MODER);
  protected readonly authenticated = this.auth.authenticated;

  protected readonly ModeratorAttention = ModeratorAttention;
  protected readonly ContentReportEntityType = ContentReportEntityType;

  protected readonly voting = signal<ReadonlySet<string>>(new Set());
  constructor() {
    effect(() => {
      const ids = new Set(this.messages().map((message) => message.id));
      this.editForms.update((forms) => new Map([...forms].filter(([id]) => ids.has(id))));
    });
  }

  ngOnInit(): void {
    this.usersResource = rxResource({
      // Suffixed with typeID/itemID read once at construction time - see the identical note on
      // Comments.dataResource in ../comments/comments.ts.
      id: `comments-list-users-${this.typeID()}-${this.itemID()}`,
      injector: this.#injector,
      // A comma-joined string rather than the id array: a resource compares params by identity,
      // and a fresh array every recomputation makes it restart on hydration - throwing away the
      // value that arrived over TransferState and blanking every author on the page until the
      // refetch lands (or for good, if it comes back empty).
      params: () => [...new Set(this.messages().map((message) => message.authorId))].join(','),
      // A plain object rather than a Map: TransferState round-trips resource values through
      // JSON.stringify/JSON.parse for hydration, and Map instances serialize to '{}' (no own
      // enumerable properties, no toJSON), losing all entries.
      stream: ({params: userIds}): Observable<Record<string, User>> => {
        if (userIds.length === 0) {
          return of({});
        }
        return this.#userService.getUserMap$(userIds.split(',')).pipe(
          map((userMap) => Object.fromEntries(userMap)),
          // getUserMap$ leaves out users the backend doesn't return (deleted or anonymous), so
          // this only catches a genuine RPC failure - degrade to showing no user rather than
          // erroring the whole resource over it.
          catchError(() => of({})),
        );
      },
    });
  }

  protected async vote(message: CommentMessage, value: -1 | 1) {
    const id = message.id;
    if (this.voting().has(id) || message.deleted || message.userVote === value) return;
    this.voting.update((ids) => new Set(ids).add(id));
    try {
      const result = await firstValueFrom(
        this.#commentsGrpc.voteComment(new CommentsVoteCommentRequest({commentId: id, vote: value})),
      );
      const current = this.messages().find((m) => m.id === id);
      if (current) {
        current.userVote = value;
        current.vote = result.votes;
      }
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      this.voting.update((ids) => {
        const next = new Set(ids);
        next.delete(id);
        return next;
      });
    }
  }
  protected async setIsDeleted(message: CommentInList, value: boolean) {
    const id = message.id;
    if (this.changing().has(id) || message.deleted === value || this.editForms().get(id)?.().submitting()) return;
    this.changing.update((ids) => new Set(ids).add(id));
    try {
      await firstValueFrom(
        this.#commentsGrpc.setDeleted(new CommentsSetDeletedRequest({commentId: id, deleted: value})),
      );
      const current = this.messages().find((item) => item.id === id);
      if (current) {
        current.deleted = value;
        if (value) {
          current.showReply = false;
          this.cancelEdit(current);
        }
      }
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      this.changing.update((ids) => {
        const next = new Set(ids);
        next.delete(id);
        return next;
      });
    }
  }

  protected reply(message: CommentInList, resolve: boolean) {
    message.showReply = true;
    message.resolve = resolve;
  }

  protected startEdit(message: CommentInList): void {
    if (message.deleted || this.changing().has(message.id) || this.editForms().has(message.id)) {
      return;
    }
    const editForm = form(
      signal(message.text),
      (path) => {
        validate(path, ({value}) => validateComment(value()));
        disabled(path, {when: ({state}) => state.submitting()});
      },
      {injector: this.#injector},
    );
    this.editForms.update((forms) => new Map(forms).set(message.id, editForm));
  }

  protected cancelEdit(message: CommentInList): void {
    if (this.editForms().get(message.id)?.().submitting()) {
      return;
    }
    this.editForms.update((forms) => {
      const next = new Map(forms);
      next.delete(message.id);
      return next;
    });
  }

  protected saveEdit(message: CommentInList): void {
    const editForm = this.editForms().get(message.id);
    if (message.deleted || this.changing().has(message.id) || !editForm) {
      return;
    }
    void submit(editForm, async () => {
      try {
        const response = await firstValueFrom(
          this.#commentsGrpc.updateComment(
            new UpdateCommentRequest({
              comment: new CommentMessage({id: message.id, text: editForm().value().trim()}),
              updateMask: new FieldMask({paths: ['text']}),
            }),
          ),
        );
        const currentMessage = this.messages().find((row) => row.id === message.id);
        if (currentMessage) {
          currentMessage.text = response.text;
          currentMessage.updateTime = response.updateTime;
        }
        this.editForms.update((forms) => {
          const next = new Map(forms);
          next.delete(message.id);
          return next;
        });
        this.#cdr.markForCheck();
      } catch (error: unknown) {
        this.#toastService.handleError(error);
      }
    });
  }

  protected showVotes(message: CommentMessage) {
    const modalRef = this.#modalService.open(CommentsVotes, {
      centered: true,
      size: 'lg',
    });
    const componentRef = getModalComponentRef<CommentsVotes>(modalRef);
    componentRef.setInput('messageID', message.id);
  }

  protected onSent(id: string) {
    this.sent.emit(id);
  }

  protected onCancel(message: CommentInList) {
    message.showReply = false;
  }
}
