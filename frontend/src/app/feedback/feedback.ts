import type {OnInit} from '@angular/core';
import type {Feedback as FeedbackBody, ReCaptchaConfig} from '@grpc/spec.pb';
import type {InvalidParams} from '@utils/invalid-params.pipe';

import {HttpClient, HttpErrorResponse} from '@angular/common/http';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  effect,
  inject,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {disabled, email, form, FormField, required, submit} from '@angular/forms/signals';
import {Router, RouterLink} from '@angular/router';
import {API_ORIGIN} from '@services/api-origin';
import {SKIP_AUTH_HEADER} from '@services/api.service';
import {AuthService} from '@services/auth-service';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {InvalidParamsPipe} from '@utils/invalid-params.pipe';
import {maxCodePoints} from '@utils/max-code-points';
import {requiredText} from '@utils/required-text';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {RecaptchaComponent, RecaptchaModule} from 'ng-recaptcha-2';
import {RemarkModule} from 'ngx-remark';
import {firstValueFrom} from 'rxjs';

import {submissionKey} from '../comments/submission';
import {ToastsService} from '../toasts/toasts.service';
import {jsonFieldViolations} from '../utils/json-field-violations';

@Component({
  selector: 'app-feedback',
  imports: [ResourceStatus, RouterLink, FormField, RecaptchaModule, InvalidParamsPipe, RemarkModule],
  templateUrl: './feedback.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Feedback implements OnInit {
  readonly #auth = inject(AuthService);
  readonly #destroyRef = inject(DestroyRef);
  readonly #http = inject(HttpClient);
  readonly #router = inject(Router);
  readonly #api = inject(API_ORIGIN);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);

  // Captcha is only required after a submit the backend rejected with a captcha
  // violation (see submit() below) - `params` returning undefined until then keeps this resource
  // idle, so the site key isn't fetched on every page view, including the SSR pass that could
  // never render <re-captcha> anyway.
  protected readonly captchaRequired = signal(false);
  protected readonly recaptchaKeyResource = rxResource({
    id: 'feedback-recaptcha-key',
    params: () => (this.captchaRequired() ? true : undefined),
    stream: () =>
      this.#http.get<ReCaptchaConfig.AsProtobufJSON>(this.#api + '/api/v3/autowp/recaptcha-config', {
        headers: {[SKIP_AUTH_HEADER]: '1'},
      }),
  });
  protected readonly invalidParams = signal<InvalidParams>({});

  private readonly captcha = viewChild(RecaptchaComponent);
  #key = submissionKey();

  readonly #retry = signal('');
  readonly #empty = {captcha: '', email: '', message: '', name: ''};
  readonly #model = signal(this.#empty);

  protected readonly form = form(this.#model, (path) => {
    disabled(path, {when: ({state}) => state.submitting()});
    required(path.captcha, {when: () => this.captchaRequired() && this.#retry() !== this.payload()});
    required(path.email);
    email(path.email);
    maxCodePoints(path.email, 255);
    requiredText(path.message);
    maxCodePoints(path.message, 65536);
    requiredText(path.name);
    maxCodePoints(path.name, 255);
  });

  constructor() {
    effect(() => {
      this.#auth.account();
      untracked(() => {
        this.#key = submissionKey();
        this.form().reset(this.#empty);
        this.invalidParams.set({});
        this.captchaRequired.set(false);
        this.#retry.set('');
      });
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.FEEDBACK});
  }

  private payload() {
    const {email, name, message} = this.#model();
    return JSON.stringify([this.#auth.account(), email.trim(), name.trim(), message.trim()]);
  }

  protected submit(): void {
    void submit(this.form, async () => {
      this.invalidParams.set({});
      const value = this.#model();
      const payload = this.payload();
      const key = this.#key;
      const account = this.#auth.account();
      const active = () => !this.#destroyRef.destroyed && key === this.#key && account === this.#auth.account();

      try {
        const feedback: FeedbackBody.AsProtobufJSON = {
          captcha: this.captchaRequired() ? value.captcha : '',
          email: value.email,
          message: value.message,
          name: value.name,
        };
        await firstValueFrom(
          this.#http.post(this.#api + '/api/v3/feedback', feedback, {
            params: {requestId: key({payload})},
            transferCache: false,
          }),
        );
        if (active() && !this.#router.currentNavigation()) {
          void this.#router.navigate(['/feedback/sent']);
        }
      } catch (error: unknown) {
        if (active()) this.handleSubmissionError(error, payload);
      }
    });
  }

  private handleSubmissionError(error: unknown, payload: string): void {
    this.captcha()?.reset();
    this.form.captcha().value.set('');
    const violations = error instanceof HttpErrorResponse ? jsonFieldViolations(error.error) : {};
    const invalid = Object.keys(violations).length > 0;
    this.#retry.set(invalid ? '' : payload);
    if (invalid) {
      this.invalidParams.set(violations);
      if (Object.hasOwn(this.invalidParams(), 'captcha')) this.captchaRequired.set(true);
    } else {
      this.#toastService.handleError(error);
    }
  }

  protected resolved(captchaResponse: null | string): void {
    this.form.captcha().value.set(captchaResponse ?? '');
  }
}
