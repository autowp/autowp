import type {OnInit} from '@angular/core';

import {DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemsRequest,
  LogEventsRequest,
  PictureFields,
  PictureListOptions,
  PicturesRequest,
} from '@grpc/spec.pb';
import {ItemsClient, LogClient, PicturesClient} from '@grpc/spec.pbsc';
import {NgbTooltip} from '@ng-bootstrap/ng-bootstrap';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {TimeAgoPipe} from '@utils/time-ago.pipe';
import {timestampToDate} from '@utils/timestamp';
import {map} from 'rxjs';

import {Paginator} from '../paginator/paginator/paginator';
import {UserLink} from '../user/user/user-link';

function uniqueIds(ids: string[] | undefined) {
  const unique = [...new Set(ids?.filter((id) => id && id !== '0'))];
  return unique.length ? unique : undefined;
}

@Component({
  selector: 'app-log',
  imports: [ResourceStatus, RouterLink, UserLink, NgbTooltip, Paginator, DatePipe, TimeAgoPipe],
  templateUrl: './log.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Log implements OnInit {
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #logClient = inject(LogClient);
  readonly #userService = inject(UserService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);

  readonly #articleId = toSignal(this.#route.queryParamMap.pipe(map((params) => params.get('article_id'))), {
    requireSync: true,
  });
  readonly #itemId = toSignal(this.#route.queryParamMap.pipe(map((params) => params.get('item_id'))), {
    requireSync: true,
  });
  readonly #page = toSignal(this.#route.queryParamMap.pipe(map((params) => pageNumber(params.getAll('page')))), {
    requireSync: true,
  });
  readonly #pictureId = toSignal(this.#route.queryParamMap.pipe(map((params) => params.get('picture_id'))), {
    requireSync: true,
  });
  readonly #userId = toSignal(this.#route.queryParamMap.pipe(map((params) => params.get('user_id'))), {
    requireSync: true,
  });

  protected readonly responseResource = rxResource({
    id: `log-events-${this.#articleId() ?? ''}-${this.#itemId() ?? ''}-${this.#page()}-${this.#pictureId() ?? ''}-${this.#userId() ?? ''}`,
    params: () => ({
      articleId: this.#articleId(),
      itemId: this.#itemId(),
      page: this.#page(),
      pictureId: this.#pictureId(),
      userId: this.#userId(),
    }),
    stream: ({params: {articleId, itemId, page, pictureId, userId}}) =>
      this.#logClient.getEvents(
        new LogEventsRequest({
          articleId: articleId ?? undefined,
          itemId: itemId ?? undefined,
          page,
          pictureId: pictureId ?? undefined,
          userId: userId ?? undefined,
        }),
      ),
  });

  protected readonly response = computed(() =>
    this.responseResource.hasValue() ? this.responseResource.value() : undefined,
  );

  protected readonly usersResource = rxResource({
    params: () => uniqueIds(this.response()?.items?.map((event) => event.userId)),
    stream: ({params}) => this.#userService.getUserMap$(params, {authenticated: true}),
  });

  protected readonly itemsResource = rxResource({
    params: () => uniqueIds(this.response()?.items?.flatMap((event) => event.items)),
    stream: ({params: ids}) =>
      this.#itemsClient
        .list(
          new ItemsRequest({
            fields: new ItemFields({nameHtml: true}),
            language: this.#languageService.language,
            options: new ItemListOptions({ids}),
            limit: ids.length,
            skipPaginator: true,
          }),
        )
        .pipe(map((response) => new Map((response.items ?? []).map((item) => [item.id, item])))),
  });

  protected readonly picturesResource = rxResource({
    params: () => uniqueIds(this.response()?.items?.flatMap((event) => event.pictures)),
    stream: ({params: ids}) =>
      this.#picturesClient
        .getPictures(
          new PicturesRequest({
            fields: new PictureFields({nameHtml: true}),
            language: this.#languageService.language,
            limit: ids.length,
            options: new PictureListOptions({ids}),
          }),
        )
        .pipe(map((response) => new Map((response.items ?? []).map((picture) => [picture.id, picture])))),
  });

  protected readonly users = computed(() => (this.usersResource.hasValue() ? this.usersResource.value() : undefined));
  protected readonly items = computed(() => (this.itemsResource.hasValue() ? this.itemsResource.value() : undefined));
  protected readonly pictures = computed(() =>
    this.picturesResource.hasValue() ? this.picturesResource.value() : undefined,
  );
  protected readonly timestampToDate = timestampToDate;

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.LOG});
  }
}
