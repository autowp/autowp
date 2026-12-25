import type {ContentReportEntityType} from '@grpc/spec.pb';
import type {InvalidParams} from '@utils/invalid-params.pipe';

import {ChangeDetectionStrategy, Component, effect, inject, input, signal, untracked, viewChild} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {disabled, form, FormField, required, submit} from '@angular/forms/signals';
import {ContentReportReason, CreateContentReportRequest} from '@grpc/spec.pb';
import {AutowpClient} from '@grpc/spec.pbsc';
import {NgbTooltip} from '@ng-bootstrap/ng-bootstrap';
import {AuthService} from '@services/auth-service';
import {ReCaptchaService} from '@services/recaptcha';
import {InvalidParamsPipe} from '@utils/invalid-params.pipe';
import {maxCodePoints} from '@utils/max-code-points';
import {requiredText} from '@utils/required-text';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {hasGrpcStatus} from 'app/grpc';
import {StatusCode} from 'grpc-web-client/statuscode';
import {RecaptchaComponent, RecaptchaModule} from 'ng-recaptcha-2';
import {firstValueFrom} from 'rxjs';

import {submissionKey} from '../comments/submission';
import {ToastsService} from '../toasts/toasts.service';
import {reportFieldErrors, reportMessageLimit} from './report-validation';
// Reusable "Report" control for a picture or a comment. Renders a link that expands an inline
// form (reason + details, plus a captcha for anonymous visitors) and posts a content report
// (DSA Art. 16). Once submitted it collapses to a short acknowledgement for the session.
@Component({
  selector: 'app-report-button',
  imports: [ResourceStatus, FormField, RecaptchaModule, InvalidParamsPipe, NgbTooltip],
  templateUrl: './report-button.html',
  styleUrl: './report-button.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ReportButton {
  readonly #autowp = inject(AutowpClient);
  readonly #auth = inject(AuthService);
  readonly #reCaptcha = inject(ReCaptchaService);
  readonly #toasts = inject(ToastsService);

  public readonly entityType = input.required<ContentReportEntityType>();
  public readonly entityId = input.required<number | string>();
  public readonly large = input(false);

  protected readonly open = signal(false);
  protected readonly done = signal<'alreadyOpen' | 'sent' | undefined>(undefined);
  protected readonly invalidParams = signal<InvalidParams>({});

  protected readonly authenticated = this.#auth.authenticated;

  protected readonly ContentReportReason = ContentReportReason;
  protected readonly reasons: {label: string; value: ContentReportReason}[] = [
    {label: $localize`Copyright infringement`, value: ContentReportReason.CONTENT_REPORT_REASON_COPYRIGHT},
    {label: $localize`Illegal or prohibited content`, value: ContentReportReason.CONTENT_REPORT_REASON_ILLEGAL},
    {label: $localize`Spam or advertising`, value: ContentReportReason.CONTENT_REPORT_REASON_SPAM},
    {label: $localize`Disclosure of private information`, value: ContentReportReason.CONTENT_REPORT_REASON_PRIVACY},
    {label: $localize`Other`, value: ContentReportReason.CONTENT_REPORT_REASON_OTHER},
  ];

  private readonly captcha = viewChild(RecaptchaComponent);
  #key = submissionKey();
  readonly #retry = signal('');

  // Only fetched once the form is open for an anonymous visitor - authenticated reports need no
  // captcha, and this keeps the site key off every picture/comment view.
  protected readonly recaptchaKeyResource = rxResource({
    // eslint-disable-next-line local-angular/resource-auth-id -- Auth only gates the request for a shared public site key.
    id: 'report-recaptcha-key',
    params: () => {
      if (this.authenticated() === undefined) return undefined;
      return this.open() && !this.authenticated() ? true : undefined;
    },
    stream: () => this.#reCaptcha.get$(),
  });

  readonly #empty = {
    captcha: '',
    message: '',
    reason: String(ContentReportReason.CONTENT_REPORT_REASON_COPYRIGHT),
  };
  readonly #model = signal(this.#empty);
  protected readonly form = form(this.#model, (path) => {
    disabled(path, {when: ({state}) => state.submitting()});
    required(path.captcha, {
      when: () =>
        !this.authenticated() &&
        this.#retry() !== JSON.stringify([this.#model().reason, this.#model().message.trim()]) &&
        (!this.recaptchaKeyResource.hasValue() || this.recaptchaKeyResource.value().enabled),
    });
    requiredText(path.message);
    maxCodePoints(path.message, reportMessageLimit);
  });

  constructor() {
    effect(() => {
      this.#auth.account();
      this.entityId();
      this.entityType();
      untracked(() => {
        this.open.set(false);
        this.done.set(undefined);
        this.invalidParams.set({});
        this.#retry.set('');
        this.#key = submissionKey();
        this.form().reset(this.#empty);
      });
    });
  }

  protected toggle(): void {
    if (this.form().submitting()) return;
    this.form.captcha().value.set('');
    this.open.update((v) => !v);
  }

  protected resolved(response: null | string): void {
    this.form.captcha().value.set(response ?? '');
  }

  protected submit(): void {
    const current = this.form;
    const key = this.#key;
    void submit(current, async () => {
      this.invalidParams.set({});
      const value = current().value();
      const payload = JSON.stringify([value.reason, value.message.trim()]);

      try {
        await firstValueFrom(
          this.#autowp.createContentReport(
            new CreateContentReportRequest({
              requestId: this.#key({payload}),
              captcha: value.captcha,
              entityId: `${this.entityId()}`,
              entityType: this.entityType(),
              message: value.message.trim(),
              reason:
                this.reasons.find((reason) => `${reason.value}` === value.reason)?.value ??
                ContentReportReason.CONTENT_REPORT_REASON_COPYRIGHT,
            }),
          ),
        );
        if (key === this.#key) {
          this.done.set('sent');
          this.open.set(false);
        }
      } catch (error: unknown) {
        if (key !== this.#key) {
          return;
        }
        if (hasGrpcStatus(error, StatusCode.FAILED_PRECONDITION)) {
          this.done.set('alreadyOpen');
          this.open.set(false);
          return;
        }
        this.captcha()?.reset();
        current.captcha().value.set('');
        const fields = reportFieldErrors(error);
        this.#retry.set(fields ? '' : payload);
        if (fields) {
          this.invalidParams.set(fields);
        } else {
          this.#toasts.handleError(error);
        }
      }
    });
  }
}
