import type {MessageSummary} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {computed, inject, Service, signal} from '@angular/core';
import {rxResource, toObservable, toSignal} from '@angular/core/rxjs-interop';
import {PRIMARY_OUTLET, Router} from '@angular/router';
import {CreateMessageRequest, Message, MessagingClearFolder, MessagingDeleteMessage} from '@grpc/spec.pb';
import {MessagingClient} from '@grpc/spec.pbsc';
import {Empty} from '@ngx-grpc/well-known-types';
import {auditTime, finalize, map, scan} from 'rxjs';

import {AuthService} from './auth-service';
import {MessagingWebSocketService} from './messaging-ws.service';

@Service()
export class MessageService {
  readonly #auth = inject(AuthService);
  readonly #messagingClient = inject(MessagingClient);
  readonly #ws = inject(MessagingWebSocketService);

  readonly #router = inject(Router);
  readonly clientId = this.#ws.clientId;
  readonly #remote = toSignal(
    this.#ws.messagesChanged$.pipe(
      scan(
        (previous, scope) => ({
          system: previous.system + Number(scope === 'all' || scope === 'system'),
          personal: previous.personal + Number(scope === 'all' || scope === 'personal'),
          counts: previous.counts + 1,
        }),
        {system: 0, personal: 0, counts: 0},
      ),
    ),
    {requireSync: true},
  );
  readonly #local = signal(0);
  readonly #read = signal(0);
  readonly #personal = computed(() => this.#remote().personal);
  readonly #system = computed(() => this.#remote().system);
  readonly #revision = computed(() => this.#local() + this.#read() + this.#remote().counts);
  // Coalesce the local response and the server's acknowledgement of the same commit.
  readonly #countsRevision = toSignal(toObservable(this.#revision).pipe(auditTime(75)), {initialValue: 1});
  readonly #inAccount = computed(() => {
    const url = this.#router.lastSuccessfulNavigation()?.finalUrl;
    return url ? url.root.children[PRIMARY_OUTLET]?.segments[0]?.path === 'account' : undefined;
  });

  readonly counts = rxResource({
    params: () => {
      const account = this.#auth.account();
      const full = this.#inAccount();
      return account && full !== undefined ? {account, full, changed: this.#countsRevision()} : undefined;
    },
    stream: ({params}): Observable<{count: number; summary: MessageSummary | undefined}> =>
      params.full
        ? this.#messagingClient
            .getMessagesSummary(new Empty())
            .pipe(map((summary) => ({summary, count: summary.inboxNewCount + summary.systemNewCount})))
        : this.#messagingClient.getMessagesNewCount(new Empty()).pipe(map(({count}) => ({summary: undefined, count}))),
  });

  public changed(folder: string) {
    return this.#local() + (folder === 'system' ? this.#system() : this.#personal());
  }

  public seen(messages: Message[]) {
    if (messages.some((message) => message.isNew)) this.#read.update((value) => value + 1);
  }

  private changedLocally() {
    const account = this.#auth.account();
    return () => {
      if (account === this.#auth.account()) this.#local.update((value) => value + 1);
    };
  }

  public clearFolder$(folder: string): Observable<object> {
    return this.#messagingClient
      .clearFolder(new MessagingClearFolder({folder, clientId: this.clientId}))
      .pipe(finalize(this.changedLocally()));
  }

  public deleteMessage$(messageId: string): Observable<object> {
    return this.#messagingClient
      .deleteMessage(new MessagingDeleteMessage({messageId, clientId: this.clientId}))
      .pipe(finalize(this.changedLocally()));
  }

  public send$(userId: string, text: string, requestId: string): Observable<object> {
    return this.#messagingClient
      .createMessage(
        new CreateMessageRequest({
          requestId,
          clientId: this.clientId,
          message: new Message({
            text: text,
            toUserId: userId,
          }),
        }),
      )
      .pipe(finalize(this.changedLocally()));
  }
}
