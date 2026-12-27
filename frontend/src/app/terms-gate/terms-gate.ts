import type {ElementRef} from '@angular/core';
import type {AcceptTermsRequest} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {
  afterRenderEffect,
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  inject,
  input,
  signal,
  viewChild,
} from '@angular/core';
import {takeUntilDestroyed} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {API_ORIGIN} from '@services/api-origin';
import {AuthService} from '@services/auth-service';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {errorMessage} from 'app/api-error';

// This is the revision bundled in tos/terms.ts, checked against users.TermsVersion.
const TERMS_VERSION = 1;

@Component({
  selector: 'app-terms-gate',
  imports: [RouterLink, ResourceStatus],
  templateUrl: './terms-gate.html',
  styleUrl: './terms-gate.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TermsGate {
  readonly #http = inject(HttpClient);
  readonly #base = inject(API_ORIGIN) + '/api/v3';
  readonly #destroy = inject(DestroyRef);
  protected readonly auth = inject(AuthService);
  private readonly dialog = viewChild.required<ElementRef<HTMLDialogElement>>('dialog');
  readonly compact = input(false);
  protected readonly submitting = signal(false);
  protected readonly failure = signal('');
  constructor() {
    afterRenderEffect((onCleanup) => {
      const dialog = this.dialog().nativeElement;
      if (this.compact()) dialog.show();
      else dialog.showModal();
      onCleanup(() => {
        dialog.close();
      });
    });
  }
  protected accept(userId: string) {
    if (this.submitting() || this.auth.user()?.id !== userId) return;
    this.submitting.set(true);
    this.failure.set('');
    this.#http
      .put(this.#base + '/account/terms-acceptance', {
        userId,
        version: TERMS_VERSION,
      } satisfies AcceptTermsRequest.AsProtobufJSON)
      .pipe(takeUntilDestroyed(this.#destroy))
      .subscribe({
        error: (err: unknown) => {
          this.submitting.set(false);
          if (this.auth.user()?.id === userId) this.failure.set(errorMessage(err));
        },
        next: () => {
          this.submitting.set(false);
          this.auth.markTermsAccepted(userId);
        },
      });
  }
}
