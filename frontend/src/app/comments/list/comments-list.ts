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
import {FieldMask, Timestamp} from '@ngx-grpc/well-known-types';
import {AuthService, Role} from '@services/auth-service';
import {JsonApi} from '@services/json-api';
import {getModalComponentRef} from '@utils/modal-component-ref';
import {TimeAgoPipe} from '@utils/time-ago.pipe';
import {timestampToDate} from '@utils/timestamp';
import {UserText} from '@utils/user-text/user-text';
import {hasGrpcStatus} from 'app/grpc';
import {StatusCode} from 'grpc-web-client/statuscode';
import {firstValueFrom, map} from 'rxjs';

import {ReportButton} from '../../report/report-button';
import {ToastsService} from '../../toasts/toasts.service';
import {UserLink} from '../../user/user/user-link';
import {commentFromJson} from '../comment-json';
import {CommentsForm} from '../form/comments-form';
import {validateComment} from '../validate-comment';
import {CommentsVotes} from '../votes/comments-votes';

@Component({
  selector: 'app-comments-list',
  imports: [NgbTooltip, UserLink, RouterLink, UserText, CommentsForm, DatePipe, TimeAgoPipe, FormField, ReportButton],
  templateUrl: './comments-list.html',
  styleUrl: './comments-list.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CommentsList {
  readonly #jsonApi = inject(JsonApi);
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
  readonly messages = input.required<CommentMessage[]>();
  readonly users = input<Record<string, User>>();
  readonly deep = input.required<number>();

  readonly sent = output<{deep: number; id: string; parentId: string}>();
  readonly #replies = signal(new Map<string, boolean>());
  readonly removed = output<boolean>();

  protected readonly currentUser = this.auth.user;

  protected readonly editForms = signal(
    new Map<string, {field: FieldTree<string>; needsRefresh?: boolean; original: string}>(),
  );

  readonly #removed = signal<ReadonlySet<string>>(new Set());
  protected readonly changing = signal<ReadonlySet<string>>(new Set());
  protected readonly rows = computed(() => {
    const usersById = this.users() ?? {};
    const currentUser = this.currentUser();
    const editForms = this.editForms();
    const replies = this.#replies();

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
        editForm: message.deleted ? undefined : editForms.get(message.id)?.field,
        resolve: replies.get(message.id),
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
      const ids = new Set(
        this.messages()
          .filter((message) => !message.deleted)
          .map((message) => message.id),
      );
      this.#replies.update((forms) => new Map([...forms].filter(([id]) => ids.has(id))));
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
  protected async setIsDeleted(message: CommentMessage, value: boolean) {
    const id = message.id;
    const account = this.auth.account();
    if (this.changing().has(id) || message.deleted === value || this.editForms().get(id)?.field().submitting()) return;
    this.changing.update((ids) => new Set(ids).add(id));
    try {
      const result = await firstValueFrom(
        this.#commentsGrpc.updateComment(
          new UpdateCommentRequest({
            comment: new CommentMessage({
              id,
              deleted: value,
              deletedAt: message.deletedAt ? new Timestamp(message.deletedAt) : undefined,
            }),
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
        current.deletedAt = result.deletedAt;
        if (value) {
          this.onCancel(current);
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

  protected reply(message: CommentMessage, resolve: boolean) {
    this.#replies.update((forms) => new Map(forms).set(message.id, resolve));
  }

  protected startEdit(message: CommentMessage): void {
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

  protected cancelEdit(message: CommentMessage): void {
    if (this.editForms().get(message.id)?.field().submitting()) {
      return;
    }
    this.editForms.update((forms) => {
      const next = new Map(forms);
      next.delete(message.id);
      return next;
    });
  }

  protected acceptRevision(message: CommentMessage) {
    const edit = this.editForms().get(message.id);
    if (edit) this.editForms.update((forms) => new Map(forms).set(message.id, {...edit, original: message.text}));
  }

  protected saveEdit(message: CommentMessage): void {
    const edit = this.editForms().get(message.id);
    const editForm = edit?.field;
    if (
      message.deleted ||
      this.changing().has(message.id) ||
      !editForm ||
      edit.needsRefresh ||
      edit.original !== message.text
    ) {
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
        if (hasGrpcStatus(error, StatusCode.ABORTED, StatusCode.FAILED_PRECONDITION))
          await this.refreshEdit(message.id);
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

  protected async refreshEdit(id: string) {
    const edit = this.editForms().get(id);
    if (!edit) return;
    this.editForms.update((forms) => new Map(forms).set(id, {...edit, needsRefresh: true}));
    try {
      const latest = await firstValueFrom(
        this.#jsonApi
          .get<CommentMessage.AsProtobufJSON>(`comments/${encodeURIComponent(id)}`, {'fields.text': true})
          .pipe(map(commentFromJson)),
      );
      const current = this.messages().find((row) => row.id === id);
      if (!current || this.#destroy.destroyed) return;
      current.text = latest.text;
      current.updateTime = latest.updateTime;
      current.deleted = latest.deleted;
      current.deletedAt = latest.deletedAt;
      this.editForms.update((forms) => {
        const next = new Map(forms);
        if (latest.deleted) next.delete(id);
        else if (next.get(id)?.field === edit.field) next.set(id, {...edit, needsRefresh: false});
        return next;
      });
    } catch (error) {
      this.#toastService.handleError(error);
    }
  }

  protected onSent(id: string, message: CommentMessage, resolve: boolean) {
    if (resolve) message.moderatorAttention = ModeratorAttention.COMPLETE;
    this.onCancel(message);
    this.sent.emit({id, parentId: message.id, deep: this.deep()});
  }

  protected onCancel(message: CommentMessage) {
    this.#replies.update((forms) => {
      const next = new Map(forms);
      next.delete(message.id);
      return next;
    });
  }
}
