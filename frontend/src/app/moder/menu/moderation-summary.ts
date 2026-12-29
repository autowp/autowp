import type {GetModerationSummaryResponse} from '@grpc/models';

import {HttpClient} from '@angular/common/http';
import {computed, inject, Service, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {API_ORIGIN} from '@services/api-origin';
import {AuthService, Role} from '@services/auth-service';
import {tap} from 'rxjs';

const FRESH_FOR_MS = 60_000;

@Service()
export class ModerationSummary {
  readonly #auth = inject(AuthService);
  readonly #http = inject(HttpClient);
  readonly #url = inject(API_ORIGIN) + '/api/v3/moderation/summary';
  readonly #moder = this.#auth.hasRole(Role.MODER);
  readonly account = computed(() => (this.#moder() ? this.#auth.account() : undefined));
  readonly #session = computed(() =>
    this.account()
      ? {
          requested: signal(false),
          counts: signal<GetModerationSummaryResponse | undefined>(undefined),
          receivedAt: 0,
        }
      : undefined,
  );
  readonly counts = computed(() => this.#session()?.counts());

  readonly resource = rxResource({
    params: () => {
      const session = this.#session();
      return session?.requested() ? session : undefined;
    },
    stream: ({params: session}) =>
      this.#http.get<GetModerationSummaryResponse>(this.#url, {transferCache: false}).pipe(
        tap((counts) => {
          session.receivedAt = Date.now();
          session.counts.set(counts);
        }),
      ),
  });

  opened(): void {
    const session = this.#session();
    if (!session) return;
    if (!session.requested()) session.requested.set(true);
    else if (!this.resource.isLoading() && Date.now() - session.receivedAt >= FRESH_FOR_MS) this.resource.reload();
  }
}
