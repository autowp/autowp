import type {FieldTree} from '@angular/forms/signals';
import type {CommentsType, User} from '@grpc/spec.pb';

import {DatePipe} from '@angular/common';
import {
  ChangeDetectionStrategy,
  ChangeDetectorRef,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  Injector,
  input,
  output,
  signal,
} from '@angular/core';
import {disabled, form, FormField, submit, validate} from '@angular/forms/signals';
import {RouterLink} from '@angular/router';
import {
  CommentMessage,
  CommentsVoteCommentRequest,
  ContentReportEntityType,
  ModeratorAttention,
  UpdateCommentRequest,
} from '@grpc/spec.pb';
import {CommentsClient} from '@grpc/spec.pbsc';
import {NgbModal, NgbTooltip} from '@ng-bootstrap/ng-bootstrap';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {AuthService, Role} from '@services/auth-service';
import {getModalComponentRef} from '@utils/modal-component-ref';
import {TimeAgoPipe} from '@utils/time-ago.pipe';
import {timestampToDate} from '@utils/timestamp';
import {UserText} from '@utils/user-text/user-text';
import {firstValueFrom} from 'rxjs';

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
export class CommentsList {
  protected readonly auth = inject(AuthService);
  readonly #modalService = inject(NgbModal);
  readonly #toastService = inject(ToastsService);
  readonly #commentsGrpc = inject(CommentsClient);

  readonly #injector = inject(Injector);
  readonly #destroy = inject(DestroyRef);
  readonly #cdr = inject(ChangeDetectorRef);

  readonly closed = input(false);
  readonly itemID = input.required<string>();
  readonly typeID = input.required<CommentsType>();
  readonly messages = input.required<CommentInList[]>();
  readonly users = input<Record<string, User>>();
  readonly deep = input.required<number>();

  readonly sent = output<string>();
  readonly removed = output<boolean>();

  protected readonly currentUser = this.auth.user;

  protected readonly editForms = signal(new Map<string, {field: FieldTree<string>; original: string}>());

  readonly #removed = signal<ReadonlySet<string>>(new Set());
  protected readonly changing = signal<ReadonlySet<string>>(new Set());
  protected readonly rows = computed(() => {
    const usersById = this.users() ?? {};
    const currentUser = this.currentUser();
    const editForms = this.editForms();

    return this.messages()
      .filter((message) => !this.#removed().has(message.id))
      .map((message) => ({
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
        editForm: editForms.get(message.id)?.field,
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
    const account = this.auth.account();
    if (this.changing().has(id) || message.deleted === value || this.editForms().get(id)?.field().submitting()) return;
    this.changing.update((ids) => new Set(ids).add(id));
    try {
      const result = await firstValueFrom(
        this.#commentsGrpc.updateComment(
          new UpdateCommentRequest({
            comment: new CommentMessage({id, deleted: value}),
            updateMask: new FieldMask({paths: ['deleted']}),
          }),
        ),
      );
      if (this.#destroy.destroyed || account !== this.auth.account()) return;
      const current = this.messages().find((item) => item.id === id);
      if (current) {
        if (result.removed) {
          this.#removed.update((ids) => new Set(ids).add(id));
          this.removed.emit(result.topicDeleted);
          return;
        }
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
    this.editForms.update((forms) => new Map(forms).set(message.id, {field: editForm, original: message.text}));
  }

  protected cancelEdit(message: CommentInList): void {
    if (this.editForms().get(message.id)?.field().submitting()) {
      return;
    }
    this.editForms.update((forms) => {
      const next = new Map(forms);
      next.delete(message.id);
      return next;
    });
  }

  protected saveEdit(message: CommentInList): void {
    const edit = this.editForms().get(message.id);
    const editForm = edit?.field;
    if (message.deleted || this.changing().has(message.id) || !editForm) {
      return;
    }
    void submit(editForm, async () => {
      try {
        const response = await firstValueFrom(
          this.#commentsGrpc.updateComment(
            new UpdateCommentRequest({
              expectedText: edit.original,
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
