import type {OnChanges, SimpleChanges} from '@angular/core';
import type {ContentReportEntityType} from '@grpc/spec.pb';
import type {InvalidParams} from '@utils/invalid-params.pipe';

import {ChangeDetectionStrategy, Component, inject, Injector, input, signal, viewChild} from '@angular/core';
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
export class ReportButton implements OnChanges {
  readonly #autowp = inject(AutowpClient);
  readonly #injector = inject(Injector);
  readonly #auth = inject(AuthService);
  readonly #reCaptcha = inject(ReCaptchaService);
  readonly #toasts = inject(ToastsService);

  public readonly entityType = input.required<ContentReportEntityType>();
  public readonly entityId = input.required<number | string>();
  public readonly large = input(false);

  protected readonly open = signal(false);
  protected readonly done = signal(false);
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

  protected form = this.createForm();

  ngOnChanges(changes: SimpleChanges<ReportButton>): void {
    const {entityId, entityType} = changes;
    if ((entityId && !entityId.firstChange) || (entityType && !entityType.firstChange)) {
      this.open.set(false);
      this.done.set(false);
      this.invalidParams.set({});
      // A pending submission still owns the previous form's submitting state.
      this.#key = submissionKey();
      this.form = this.createForm();
    }
  }

  private createForm() {
    return form(
      signal({captcha: '', message: '', reason: String(ContentReportReason.CONTENT_REPORT_REASON_COPYRIGHT)}),
      (path) => {
        disabled(path, {when: ({state}) => state.submitting()});
        required(path.captcha, {
          when: () =>
            !this.authenticated() &&
            (!this.recaptchaKeyResource.hasValue() || this.recaptchaKeyResource.value().enabled),
        });
        requiredText(path.message);
        maxCodePoints(path.message, reportMessageLimit);
      },
      {injector: this.#injector},
    );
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
    void submit(current, async () => {
      this.invalidParams.set({});
      const value = current().value();

      try {
        await firstValueFrom(
          this.#autowp.createContentReport(
            new CreateContentReportRequest({
              requestId: this.authenticated()
                ? ''
                : this.#key({
                    entityId: this.entityId(),
                    entityType: this.entityType(),
                    reason: value.reason,
                    message: value.message.trim(),
                  }),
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
        if (current === this.form) {
          this.done.set(true);
          this.open.set(false);
        }
      } catch (error: unknown) {
        if (current !== this.form) {
          return;
        }
        this.captcha()?.reset();
        current.captcha().value.set('');
        const fields = reportFieldErrors(error);
        if (fields) {
          this.invalidParams.set(fields);
        } else {
          this.#toasts.handleError(error);
        }
      }
    });
  }
}
