import type {OnInit} from '@angular/core';
import type {InvalidParams} from '@utils/invalid-params.pipe';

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
import {CreateFeedbackRequest} from '@grpc/spec.pb';
import {AutowpClient} from '@grpc/spec.pbsc';
import {GrpcStatusEvent} from '@ngx-grpc/common';
import {AuthService} from '@services/auth-service';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ReCaptchaService} from '@services/recaptcha';
import {InvalidParamsPipe} from '@utils/invalid-params.pipe';
import {maxCodePoints} from '@utils/max-code-points';
import {requiredText} from '@utils/required-text';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {RecaptchaComponent, RecaptchaModule} from 'ng-recaptcha-2';
import {RemarkModule} from 'ngx-remark';
import {firstValueFrom} from 'rxjs';

import {submissionKey} from '../comments/submission';
import {extractFieldViolations, fieldViolations2InvalidParams} from '../grpc';
import {ToastsService} from '../toasts/toasts.service';

@Component({
  selector: 'app-feedback',
  imports: [ResourceStatus, RouterLink, FormField, RecaptchaModule, InvalidParamsPipe, RemarkModule],
  templateUrl: './feedback.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Feedback implements OnInit {
  readonly #auth = inject(AuthService);
  readonly #destroyRef = inject(DestroyRef);
  readonly #autowpClient = inject(AutowpClient);
  readonly #router = inject(Router);
  readonly #reCaptchaService = inject(ReCaptchaService);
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
    stream: () => this.#reCaptchaService.get$(),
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
        await firstValueFrom(
          this.#autowpClient.createFeedback(
            new CreateFeedbackRequest({
              requestId: this.#key({payload}),
              feedback: {
                captcha: this.captchaRequired() ? value.captcha : '',
                email: value.email,
                message: value.message,
                name: value.name,
              },
            }),
          ),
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
    const violations = error instanceof GrpcStatusEvent ? extractFieldViolations(error) : [];
    this.#retry.set(violations.length ? '' : payload);
    if (violations.length > 0) {
      this.invalidParams.set(fieldViolations2InvalidParams(violations));
      if (Object.hasOwn(this.invalidParams(), 'captcha')) this.captchaRequired.set(true);
    } else {
      this.#toastService.handleError(error);
    }
  }

  protected resolved(captchaResponse: null | string): void {
    this.form.captcha().value.set(captchaResponse ?? '');
  }
}
