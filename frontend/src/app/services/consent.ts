import type {RecordConsentRequest} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {computed, DestroyRef, inject, Service, signal} from '@angular/core';
import {API_ORIGIN} from '@services/api-origin';
import {browserWindow} from '@utils/browser-window';
import Keycloak from 'keycloak-js';

/**
 * Stored form of the visitor's cookie choice. `version` lets us re-prompt after the policy or the
 * set of categories changes; bump {@link ConsentService.VERSION} when that happens.
 */
export interface ConsentDecision {
  analytics: boolean;
  at: string;
  version: number;
}

/**
 * Records whether the visitor has accepted non-essential (currently: analytics) cookies.
 *
 * The choice lives in `localStorage`, which is itself exempt from consent (strictly necessary to
 * honour the visitor's own preference). Nothing here loads a tracker - a consumer watches
 * `analyticsAllowed()` and acts on it (see the GA loader wired up in App).
 *
 * SSR has no `localStorage`, so `decision()` starts `null` on the server and the banner is only
 * rendered in the browser.
 *
 * For a signed-in visitor every decision is also appended to a server-side log (GDPR Art. 7(1)
 * accountability); anonymous visitors' choices stay in `localStorage` only.
 */
@Service()
export class ConsentService {
  /** Bump when the privacy policy or the category set changes, to re-prompt everyone. */
  static readonly VERSION = 1;
  static readonly STORAGE_KEY = 'cookie-consent';

  readonly #keycloak = inject(Keycloak);
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3';

  readonly #window = browserWindow();
  readonly #decision = signal<ConsentDecision | null>(this.#read());
  readonly decision = this.#decision.asReadonly();

  /** true once the visitor has answered the banner for the current VERSION. */
  readonly resolved = computed(() => this.#decision() !== null);
  readonly analyticsAllowed = computed(() => this.#decision()?.analytics === true);

  constructor() {
    const win = this.#window;
    if (!win) return;
    const sync = (event: StorageEvent) => {
      if (event.key === ConsentService.STORAGE_KEY || event.key === null) this.#decision.set(this.#read());
    };
    win.addEventListener('storage', sync);
    inject(DestroyRef).onDestroy(() => {
      win.removeEventListener('storage', sync);
    });
  }

  acceptAll(): void {
    this.#write(true);
  }

  rejectAll(): void {
    this.#write(false);
  }

  set(analytics: boolean): void {
    this.#write(analytics);
  }

  /** Re-show the banner (e.g. from a "Cookie settings" footer link). */
  reopen(): void {
    this.#decision.set(null);

    if (this.#window) {
      try {
        localStorage.removeItem(ConsentService.STORAGE_KEY);
      } catch {
        // private mode / storage disabled - nothing to clear
      }
    }
  }

  #read(): ConsentDecision | null {
    if (!this.#window) {
      return null;
    }

    try {
      const raw = localStorage.getItem(ConsentService.STORAGE_KEY);
      if (!raw) {
        return null;
      }

      const parsed = JSON.parse(raw) as ConsentDecision;

      return parsed.version === ConsentService.VERSION && typeof parsed.analytics === 'boolean' ? parsed : null;
    } catch {
      return null;
    }
  }

  #write(analytics: boolean): void {
    const decision: ConsentDecision = {analytics, at: new Date().toISOString(), version: ConsentService.VERSION};
    this.#decision.set(decision);

    if (!this.#window) {
      return;
    }

    try {
      localStorage.setItem(ConsentService.STORAGE_KEY, JSON.stringify(decision));
    } catch {
      // private mode / storage disabled - the choice still applies for this session via the signal
    }

    this.#logToServer(decision);
  }

  #logToServer(decision: ConsentDecision): void {
    if (!this.#keycloak.authenticated) {
      return;
    }

    this.#http
      .post(this.#base + '/account/consents', {
        analytics: decision.analytics,
        policyVersion: decision.version,
      } satisfies RecordConsentRequest.AsProtobufJSON)
      .subscribe({
        error: () => {
          // Best-effort accountability copy; the localStorage record is what actually gates GA.
        },
      });
  }
}
