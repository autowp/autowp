import type {OnInit} from '@angular/core';
import type {FieldTree} from '@angular/forms/signals';
import type {ContentReport} from '@grpc/spec.pb';
import type {RouteParam} from '@utils/route-param';

import {DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, inject, Injector, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {disabled, form, FormField, submit, validate} from '@angular/forms/signals';
import {Router, RouterLink} from '@angular/router';
import {
  CommentMessageFields,
  ContentReportEntityType,
  ContentReportReason,
  ContentReportsRequest,
  ContentReportStatus,
  GetMessagesRequest,
  ResolveContentReportRequest,
} from '@grpc/spec.pb';
import {AutowpClient, CommentsClient} from '@grpc/spec.pbsc';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {numericEnumValue} from '@utils/numeric-enum-value';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {timestampToDate} from '@utils/timestamp';
import {hasGrpcStatus} from 'app/grpc';
import {StatusCode} from 'grpc-web-client/statuscode';
import {catchError, defer, firstValueFrom, map, throwError} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {syncPage} from '../../paginator/sync-page';
import {reportMessageLimit} from '../../report/report-validation';
import {ToastsService} from '../../toasts/toasts.service';
import {UserLink} from '../../user/user/user-link';
interface ContentReportInList {
  readonly report: ContentReport;
  readonly resolution: FieldTree<string>;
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
  readonly #autowpClient = inject(AutowpClient);
  readonly #commentsClient = inject(CommentsClient);
  readonly #userService = inject(UserService);
  readonly #toasts = inject(ToastsService);
  readonly #syncPage = syncPage();

  protected readonly resolved = signal(new Set<string>());

  readonly #filterModel = signal({
    status: `${ContentReportStatus.CONTENT_REPORT_STATUS_OPEN}`,
    entityType: `${ContentReportEntityType.CONTENT_REPORT_ENTITY_TYPE_UNSPECIFIED}`,
  });
  protected readonly filterForm = form(this.#filterModel);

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

  readonly #rowForms = new Map<string, FieldTree<string>>();

  protected readonly dataResource = rxResource({
    params: () => [this.status(), this.entityType(), this.page()] as const,
    stream: ({params: [status, entityType, page]}) =>
      defer(() => {
        this.#filterModel.set({status: `${status}`, entityType: `${entityType}`});

        return this.#autowpClient.getContentReports(new ContentReportsRequest({entityType, page, status}));
      }).pipe(
        catchError((error: unknown) => {
          this.#toasts.handleError(error);

          return throwError(() => error);
        }),
        map((response) => {
          this.#syncPage(page, response.paginator?.current);
          const currentIds = new Set(response.items?.map((item) => item.id));
          this.resolved.update((ids) => new Set([...ids].filter((id) => currentIds.has(id))));
          const previousForms = new Map(this.#rowForms);
          this.#rowForms.clear();
          return {
            paginator: response.paginator,
            reports: (response.items ?? []).map((report): ContentReportInList => {
              const resolution =
                previousForms.get(report.id) ??
                form(
                  signal(''),
                  (path) => {
                    validate(path, ({value}) =>
                      this.length(value()) > reportMessageLimit ? {kind: 'tooLong'} : undefined,
                    );
                    disabled(path, {when: ({state}) => state.submitting()});
                  },
                  {injector: this.#injector},
                );
              this.#rowForms.set(report.id, resolution);
              return {report, resolution};
            }),
          };
        }),
      ),
  });
  protected readonly data = computed(() => (this.dataResource.hasValue() ? this.dataResource.value() : undefined));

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
            ({report}) => report.entityType === ContentReportEntityType.CONTENT_REPORT_ENTITY_TYPE_COMMENT,
          )
          .map(({report}) => report.entityId),
      );
      return ids.size ? [...ids] : undefined;
    },
    stream: ({params: ids}) =>
      this.#commentsClient
        .getMessages(
          new GetMessagesRequest({
            ids,
            limit: ids.length,
            fields: new CommentMessageFields({preview: true, route: true}),
          }),
        )
        .pipe(map((response) => new Map(response.items?.map((message) => [message.id, message])))),
  });
  protected readonly users = computed(() => (this.usersResource.hasValue() ? this.usersResource.value() : undefined));
  protected readonly comments = computed(() =>
    this.commentsResource.hasValue() ? this.commentsResource.value() : undefined,
  );

  protected readonly ContentReportEntityType = ContentReportEntityType;
  protected readonly ContentReportReason = ContentReportReason;
  protected readonly ContentReportStatus = ContentReportStatus;

  protected readonly reasons: Record<number, string> = {
    [ContentReportReason.CONTENT_REPORT_REASON_COPYRIGHT]: $localize`Copyright infringement`,
    [ContentReportReason.CONTENT_REPORT_REASON_ILLEGAL]: $localize`Illegal or prohibited content`,
    [ContentReportReason.CONTENT_REPORT_REASON_SPAM]: $localize`Spam or advertising`,
    [ContentReportReason.CONTENT_REPORT_REASON_PRIVACY]: $localize`Disclosure of private information`,
    [ContentReportReason.CONTENT_REPORT_REASON_OTHER]: $localize`Other`,
  };

  protected readonly timestampToDate = timestampToDate;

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
    if (this.resolved().has(row.report.id) || row.resolution().submitting()) return;
    void submit(row.resolution, async () => {
      try {
        await firstValueFrom(
          this.#autowpClient.resolveContentReport(
            new ResolveContentReportRequest({
              accepted,
              id: row.report.id,
              resolution: row.resolution().value().trim(),
            }),
          ),
        );
      } catch (error: unknown) {
        this.#toasts.handleError(error);
        if (!hasGrpcStatus(error, StatusCode.FAILED_PRECONDITION)) return;
      }
      this.resolved.update((ids) => new Set(ids).add(row.report.id));
      this.dataResource.reload();
    });
  }
}
