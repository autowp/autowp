import type {OnInit, WritableSignal} from '@angular/core';
import type {FieldTree} from '@angular/forms/signals';
import type {CommentMessages, ContentReport} from '@grpc/spec.pb';
import type {RouteParam} from '@utils/route-param';

import {DatePipe} from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  computed,
  effect,
  inject,
  Injector,
  input,
  linkedSignal,
  signal,
  untracked,
} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {disabled, form, FormField, submit, validate} from '@angular/forms/signals';
import {Router, RouterLink} from '@angular/router';
import {ContentReportEntityType, ContentReportReason, ContentReportStatus} from '@grpc/spec.pb';
import {AuthService, Role} from '@services/auth-service';
import {JsonApi} from '@services/json-api';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {firstValueFrom, map} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {syncPage} from '../../paginator/sync-page';
import {ContentReportsApi} from '../../report/content-reports-api';
import {reportAlreadyHandled, reportMessageLimit} from '../../report/report-validation';
import {ToastsService} from '../../toasts/toasts.service';
import {UserLink} from '../../user/user/user-link';
interface ContentReportInList {
  readonly report: ContentReport.AsProtobufJSON;
  readonly resolution: FieldTree<string>;
  readonly resolved: WritableSignal<boolean>;
}

@Component({
  selector: 'app-moder-content-reports',
  imports: [ResourceStatus, FormField, RouterLink, UserLink, Paginator, DatePipe],
  templateUrl: './moder-content-reports.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerContentReports implements OnInit {
  readonly #injector = inject(Injector);
  readonly #router = inject(Router);
  readonly #pageEnv = inject(PageEnvService);
  readonly #reports = inject(ContentReportsApi);
  readonly #auth = inject(AuthService);
  readonly #jsonApi = inject(JsonApi);
  readonly #userService = inject(UserService);
  readonly #toasts = inject(ToastsService);
  readonly #syncPage = syncPage();
  readonly #isModer = this.#auth.hasRole(Role.MODER);

  readonly status = input(ContentReportStatus.CONTENT_REPORT_STATUS_OPEN, {
    transform: (value: RouteParam) =>
      numericEnumValue(ContentReportStatus, value, ContentReportStatus.CONTENT_REPORT_STATUS_OPEN),
  });

  readonly entityType = input(ContentReportEntityType.CONTENT_REPORT_ENTITY_TYPE_UNSPECIFIED, {
    // eslint-disable-next-line @angular-eslint/no-input-rename -- Preserve the public query parameter name.
    alias: 'entity_type',
    transform: (value: RouteParam) =>
      numericEnumValue(ContentReportEntityType, value, ContentReportEntityType.CONTENT_REPORT_ENTITY_TYPE_UNSPECIFIED),
  });

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  readonly #filterModel = linkedSignal(() => ({status: String(this.status()), entityType: String(this.entityType())}));
  protected readonly filterForm = form(this.#filterModel);
  protected readonly dataResource = this.#reports.list(() =>
    this.#isModer() && this.#auth.account()
      ? {
          status: ContentReportStatus[this.status()],
          entityType: ContentReportEntityType[this.entityType()],
          page: this.page(),
        }
      : undefined,
  );
  readonly #rowForms = computed(() => {
    this.#auth.account();
    this.#isModer();
    return new Map<string, Pick<ContentReportInList, 'resolution' | 'resolved'>>();
  });
  protected readonly data = computed(() => {
    if (!this.dataResource.hasValue()) return undefined;
    const response = this.dataResource.value();
    const forms = this.#rowForms();
    const previous = new Map(forms);
    forms.clear();
    const reports = (response.items ?? []).map((report): ContentReportInList => {
      const state = previous.get(report.id) ?? {
        resolved: signal(false),
        resolution: untracked(() =>
          form(
            signal(''),
            (path) => {
              validate(path, ({value}) => (this.length(value()) > reportMessageLimit ? {kind: 'tooLong'} : undefined));
              disabled(path, {when: ({state}) => state.submitting()});
            },
            {injector: this.#injector},
          ),
        ),
      };
      forms.set(report.id, state);
      return {report, ...state};
    });
    return {reports, paginator: response.paginator};
  });

  protected readonly limit = reportMessageLimit;
  protected readonly usersResource = rxResource({
    params: () => {
      const ids = this.data()
        ?.reports.flatMap(({report}) => [report.reporterId, report.resolvedBy])
        .filter((id) => id && id !== '0');
      return ids?.length ? ids : undefined;
    },
    stream: ({params}) => this.#userService.getUserMap$(params, {authenticated: true}),
  });
  protected readonly commentsResource = rxResource({
    params: () => {
      const ids = new Set(
        this.data()
          ?.reports.filter(
            ({report}) =>
              report.entityType === ContentReportEntityType[ContentReportEntityType.CONTENT_REPORT_ENTITY_TYPE_COMMENT],
          )
          .map(({report}) => report.entityId),
      );
      return ids.size ? [...ids] : undefined;
    },
    stream: ({params: ids}) =>
      this.#jsonApi
        .get<CommentMessages.AsProtobufJSON>('comments', {
          ids,
          limit: ids.length,
          fields: {preview: true, route: true},
        })
        .pipe(map((response) => new Map(response.items?.map((message) => [message.id, message])))),
  });
  protected readonly users = computed(() => (this.usersResource.hasValue() ? this.usersResource.value() : undefined));
  protected readonly comments = computed(() =>
    this.commentsResource.hasValue() ? this.commentsResource.value() : undefined,
  );

  protected readonly ContentReportEntityType = ContentReportEntityType;
  protected readonly ContentReportStatus = ContentReportStatus;

  protected readonly reasons: Record<string, string> = {
    [ContentReportReason[ContentReportReason.CONTENT_REPORT_REASON_COPYRIGHT]]: $localize`Copyright infringement`,
    [ContentReportReason[ContentReportReason.CONTENT_REPORT_REASON_ILLEGAL]]: $localize`Illegal or prohibited content`,
    [ContentReportReason[ContentReportReason.CONTENT_REPORT_REASON_SPAM]]: $localize`Spam or advertising`,
    [ContentReportReason[ContentReportReason.CONTENT_REPORT_REASON_PRIVACY]]:
      $localize`Disclosure of private information`,
    [ContentReportReason[ContentReportReason.CONTENT_REPORT_REASON_OTHER]]: $localize`Other`,
  };

  constructor() {
    effect(() => {
      if (this.dataResource.hasValue()) this.#syncPage(this.page(), this.dataResource.value().paginator?.current);
    });
  }

  protected length(text: string) {
    return Array.from(text.trim()).length;
  }

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_CONTENT_REPORTS,
    });
  }

  protected setFilter(): void {
    void this.#router.navigate([], {
      queryParams: {
        entity_type: Number(this.#filterModel().entityType) || null,
        page: null,
        status: Number(this.#filterModel().status),
      },
      queryParamsHandling: 'merge',
    });
  }

  protected resolve(row: ContentReportInList, accepted: boolean): void {
    if (row.resolved() || row.resolution().submitting()) return;
    void submit(row.resolution, async () => {
      try {
        await firstValueFrom(
          this.#reports.resolve({
            accepted,
            id: row.report.id,
            resolution: row.resolution().value().trim(),
          }),
        );
      } catch (error: unknown) {
        this.#toasts.handleError(error);
        if (!reportAlreadyHandled(error)) return;
      }
      row.resolved.set(true);
      this.dataResource.reload();
    });
  }
}
