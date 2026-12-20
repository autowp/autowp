import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemsRequest,
  PictureFields,
  PictureItemListOptions,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/spec.pb';
import {ItemsClient, PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {errorMessage, isNotFoundError, notFoundError} from 'app/grpc';
import {map, of, switchMap} from 'rxjs';

import {Paginator} from '../../../paginator/paginator/paginator';
import {Thumbnail} from '../../../thumbnail/thumbnail/thumbnail';
import {CutawayNav} from '../../cutaway-nav';

@Component({
  selector: 'app-cutaway',
  imports: [CutawayNav, RouterLink, Paginator, Thumbnail],
  templateUrl: './cutaway-brands-brand.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CutawayBrandsBrand {
  readonly #authenticated = inject(AuthService).authenticated;
  readonly #route = inject(ActivatedRoute);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);

  readonly #catname = toSignal(this.#route.paramMap.pipe(map((params) => params.get('brand') ?? '')), {
    requireSync: true,
  });

  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });

  protected readonly brandResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `cutaway-brand-${this.#catname()}`,
    params: () => this.#catname(),
    stream: ({params: catname}) =>
      this.#itemsClient
        .list(
          new ItemsRequest({
            fields: new ItemFields({
              nameHtml: true,
              nameText: true,
            }),
            language: this.#languageService.language,
            limit: 1,
            options: new ItemListOptions({
              catname,
            }),
          }),
        )
        .pipe(switchMap((response) => (response.items?.length ? of(response.items[0]) : notFoundError()))),
  });

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that, so picturesResource's params() below doesn't blow up on a non-NOT_FOUND
  // brandResource error (surfaced generically by the template instead).
  protected readonly brandData = computed(() =>
    this.brandResource.hasValue() ? this.brandResource.value() : undefined,
  );

  protected readonly picturesResource = rxResource({
    id: `cutaway-brand-pictures-${this.#catname()}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      const brand = this.brandData();

      return brand ? authenticatedParams(this.#authenticated(), {brandID: brand.id, page: this.page()}) : undefined;
    },
    stream: ({params}) =>
      this.#picturesClient.getPictures(
        new PicturesRequest({
          fields: new PictureFields({
            commentsCount: true,
            moderVote: true,
            nameHtml: true,
            nameText: true,
            thumbMedium: true,
            views: true,
            votes: true,
          }),
          language: this.#languageService.language,
          limit: 12,
          options: new PictureListOptions({
            pictureItem: new PictureItemListOptions({
              itemParentCacheAncestor: new ItemParentCacheListOptions({parentId: params.brandID}),
              perspectiveId: 9,
            }),
            status: PictureStatus.PICTURE_STATUS_ACCEPTED,
          }),
          order: PicturesRequest.Order.ORDER_ACCEPT_DATETIME_DESC,
          page: params.page,
          paginator: true,
        }),
      ),
  });

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (isNotFoundError(this.brandResource.error())) {
        this.#notFound.report();
      }
    });

    this.#pageEnv.set({pageId: PageId.CUTAWAY});
  }
}
