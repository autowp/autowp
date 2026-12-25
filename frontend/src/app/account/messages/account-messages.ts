import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {MessagingGetMessagesRequest} from '@grpc/spec.pb';
import {MessagingClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {MessageService} from '@services/message';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {PastTimeIndicator} from '@utils/past-time-indicator/past-time-indicator';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber, validID} from '@utils/route-param';
import {UserText} from '@utils/user-text/user-text';
import {notFoundError} from 'app/grpc';
import {MessageDialogService} from 'app/message-dialog/message-dialog.service';
import {Paginator} from 'app/paginator/paginator/paginator';
import {ToastsService} from 'app/toasts/toasts.service';
import {UserLink} from 'app/user/user/user-link';
import {finalize, map, of, switchMap, tap, timer} from 'rxjs';

@Component({
  selector: 'app-account-messages',
  imports: [UserLink, RouterLink, UserText, PastTimeIndicator, Paginator, ResourceStatus],
  templateUrl: './account-messages.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class AccountMessages {
  readonly #messageService = inject(MessageService);
  readonly #messageDialogService = inject(MessageDialogService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #messagingClient = inject(MessagingClient);
  readonly #userService = inject(UserService);

  readonly #auth = inject(AuthService);
  protected readonly deleting = signal(new Set<string>());
  protected readonly clearing = signal(false);
  readonly folder = input('inbox', {
    transform: (value: RouteParam) => {
      const folder = Array.isArray(value) ? value[0] : value;
      return folder === 'sent' || folder === 'system' || folder === 'dialog' ? folder : 'inbox';
    },
  });
  readonly page = input<number, RouteParam>(1, {transform: pageNumber});
  readonly userId = input<string | undefined, RouteParam>(undefined, {
    // eslint-disable-next-line @angular-eslint/no-input-rename -- Preserve the public query parameter name.
    alias: 'user_id',
    transform: (value: RouteParam) => (Array.isArray(value) ? undefined : value),
  });
  readonly #pageInfo = computed(() => {
    switch (this.folder()) {
      case 'dialog':
        return {pageId: PageId.ACCOUNT_MESSAGES_DIALOG, title: $localize`Personal messages`};
      case 'sent':
        return {pageId: PageId.ACCOUNT_MESSAGES_SENT, title: $localize`Sent`};
      case 'system':
        return {pageId: PageId.ACCOUNT_MESSAGES_SYSTEM, title: $localize`System messages`};
      default:
        return {pageId: PageId.ACCOUNT_MESSAGES, title: $localize`Inbox`};
    }
  });
  protected readonly pageName = computed(() => this.#pageInfo().title);
  protected readonly messagesResource = rxResource({
    params: () => {
      const authenticated = this.#auth.authenticated();
      if (authenticated === undefined) return undefined;
      // A defined inactive param cancels an in-flight authenticated read on logout.
      if (!authenticated) return null;
      return {
        account: this.#auth.account(),
        folder: this.folder(),
        page: this.page(),
        userId: this.folder() === 'dialog' ? this.userId() : undefined,
        changed: this.#messageService.changed(this.folder()),
      };
    },
    stream: ({params}) => {
      if (!params) return of(undefined);
      if (params.folder === 'dialog' && !validID(params.userId ?? '')) return notFoundError();
      // Resource cancellation also cancels the timer, before an obsolete RPC can start.
      return timer(50).pipe(
        switchMap(() =>
          this.#messagingClient.getMessages(
            new MessagingGetMessagesRequest({
              userId: params.userId,
              clientId: this.#messageService.clientId,
              folder: params.folder,
              page: params.page,
            }),
          ),
        ),
        tap((response) => {
          this.#messageService.seen(response.items ?? []);
        }),
        map((response) => ({
          items: (response.items ?? []).map((message) => ({
            message,
            profileId: params.folder === 'sent' ? message.toUserId : message.authorId,
          })),
          paginator: response.paginator,
          sendingBlocked: response.sendingBlocked,
        })),
      );
    },
  });
  protected readonly messages = computed(() =>
    this.messagesResource.hasValue() ? this.messagesResource.value() : undefined,
  );

  protected readonly profilesResource = rxResource({
    params: () =>
      this.messages()
        ?.items.map((row) => row.profileId)
        .filter((id) => id !== '0'),
    stream: ({params: ids}) => this.#userService.getUserMap$(ids),
  });

  constructor() {
    effect(() => {
      this.#pageEnv.set(this.#pageInfo());
    });
  }

  protected deleteMessage(id: string) {
    if (this.deleting().has(id) || this.clearing()) return;
    this.deleting.update((ids) => new Set(ids).add(id));
    this.#messageService
      .deleteMessage$(id)
      .pipe(
        finalize(() => {
          this.deleting.update((ids) => {
            const pending = new Set(ids);
            pending.delete(id);
            return pending;
          });
        }),
      )
      .subscribe({
        error: (error: unknown) => {
          this.#toastService.handleError(error);
        },
      });
  }

  protected clearFolder(folder: string) {
    if (this.clearing() || this.deleting().size) return;
    this.clearing.set(true);
    this.#messageService
      .clearFolder$(folder)
      .pipe(
        finalize(() => {
          this.clearing.set(false);
        }),
      )
      .subscribe({
        error: (response: unknown) => {
          this.#toastService.handleError(response);
        },
      });
  }

  protected openMessageForm(userId: string) {
    this.#messageDialogService.showDialog(userId);
  }
}
