import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {toObservable} from '@angular/core/rxjs-interop';
import {browserWindow} from '@utils/browser-window';
import Keycloak from 'keycloak-js';
import {defer, EMPTY, map, repeat, retry, share, startWith, switchMap} from 'rxjs';
import {webSocket} from 'rxjs/webSocket';

import {AuthService} from './auth-service';

const RECONNECT_DELAY_MS = 3000;

type Scope = 'all' | 'counts' | 'personal' | 'system';

// A missing scope on registration or reconnect invalidates both lists.
@Service()
export class MessagingWebSocketService {
  readonly #auth = inject(AuthService);
  readonly #keycloak = inject(Keycloak);
  readonly #window = browserWindow();

  readonly clientId = this.#window?.isSecureContext ? this.#window.crypto.randomUUID() : '';

  public readonly messagesChanged$: Observable<Scope> = toObservable(this.#auth.account).pipe(
    switchMap((authenticated) => {
      if (!authenticated || !this.#window) {
        return EMPTY;
      }

      return this.#connect$();
    }),
    share(),
    startWith('all' as const),
  );

  #connect$(): Observable<Scope> {
    return defer(() => {
      const location = this.#window?.location;
      const token = this.#keycloak.token;

      if (!location || !token) {
        return EMPTY;
      }

      const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
      const url = `${protocol}//${location.host}/ws/messages?access_token=${encodeURIComponent(token)}&client_id=${this.clientId}`;

      return webSocket<{scope?: Scope}>(url).pipe(map((event) => event.scope ?? 'all'));
    }).pipe(
      // Reconnect on both errors (retry) and clean closes (repeat), re-reading a fresh
      // token each time via the defer() above.
      retry({delay: RECONNECT_DELAY_MS}),
      repeat({delay: RECONNECT_DELAY_MS}),
    );
  }
}
