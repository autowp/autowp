import type {Pages, Picture} from '@grpc/models';
import type {RouteParam} from '@utils/route-param';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, effect, inject, input, RESPONSE_INIT} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {Router, RouterLink} from '@angular/router';
import {
  ItemParentCacheListOptions,
  PictureFields,
  PictureItemListOptions,
  PictureListOptions,
  PicturePathRequest,
  PicturesRequest,
  PictureStatus,
} from '@grpc/models';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PicturesApi} from '@services/pictures-api';
import {pageNumber} from '@utils/route-param';
import {errorMessage} from 'app/api-error';
import {createCatalogueBrand} from 'app/catalogue/catalogue-brand';
import {map, of} from 'rxjs';

import {chunkBy} from '../../chunk';
import {Paginator} from '../../paginator/paginator/paginator';
import {Thumbnail} from '../../thumbnail/thumbnail/thumbnail';
import {CatalogueService} from '../catalogue-service';

interface PictureRoute {
  picture: Picture;
  route: string[];
}

const PICTURES_PER_PAGE = 12;

// "Recent" here means accepted within the last year - further back stops being "recent" and is
// what the brand's full picture gallery is for.
const ACCEPTED_IN_DAYS = 365;

@Component({
  selector: 'app-catalogue-recent',
  imports: [RouterLink, Paginator, Thumbnail],
  templateUrl: './catalogue-recent.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueRecent {
  readonly #authenticated = inject(AuthService).authenticated;
  readonly #pageEnv = inject(PageEnvService);
  readonly #router = inject(Router);
  readonly #catalogue = inject(CatalogueService);
  readonly #languageService = inject(LanguageService);
  readonly #picturesApi = inject(PicturesApi);
  readonly #response = inject(RESPONSE_INIT);

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  readonly #brand = createCatalogueBrand('recent');
  protected readonly brandResource = this.#brand.brandResource;
  protected readonly brandData = this.#brand.brandData;

  protected readonly picturesResource = rxResource({
    id: `catalogue-recent-pictures-${this.#brand.catname() ?? ''}${this.#authenticated() ? '-auth' : ''}`,
    params: () => authenticatedParams(this.#authenticated(), {brand: this.brandData(), page: this.page()}),
    stream: ({
      params: {brand, page},
    }): Observable<undefined | {paginator: null | Pages; pictures: PictureRoute[][]}> => {
      if (!brand) {
        return of(undefined);
      }

      return this.#picturesApi
        .getPictures(
          PicturesRequest.create({
            fields: PictureFields.create({
              commentsCount: true,
              moderVote: true,
              nameHtml: true,
              nameText: true,
              path: PicturePathRequest.create({parentId: brand.id}),
              thumbMedium: true,
              views: true,
              votes: true,
            }),
            language: this.#languageService.language,
            limit: PICTURES_PER_PAGE,
            options: PictureListOptions.create({
              acceptedInDays: ACCEPTED_IN_DAYS,
              pictureItem: PictureItemListOptions.create({
                itemParentCacheAncestor: ItemParentCacheListOptions.create({parentId: brand.id}),
              }),
              status: PictureStatus.PICTURE_STATUS_ACCEPTED,
            }),
            order: PicturesRequest.Order.ORDER_ACCEPT_DATETIME_DESC,
            page,
            paginator: true,
          }),
        )
        .pipe(
          map((response) => {
            const pictures: PictureRoute[] = response.items.map((picture) => ({
              picture,
              route: this.#catalogue.picturePathToRoute(picture),
            }));
            return {
              paginator: response.paginator,
              pictures: chunkBy(pictures, 4),
            };
          }),
        );
    },
  });

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (!this.brandResource.hasValue()) {
        return;
      }

      this.#pageEnv.set({
        pageId: PageId.CATALOGUE_RECENT,
        title: $localize`Last pictures of ${this.brandResource.value().nameText}`,
      });
    });

    // Beyond the last page there is nothing to paginate to, so a page number past it names no
    // distinct resource - redirect callers straight to the one that does, rather than rendering an
    // empty page for every number above it.
    effect(() => {
      if (!this.picturesResource.hasValue()) {
        return;
      }

      const page = this.page();
      const last = this.picturesResource.value().paginator?.pageCount;

      if (!last || page <= last) {
        return;
      }

      const target = this.#router.createUrlTree([], {queryParams: {page: last}, queryParamsHandling: 'merge'});
      if (this.#response) {
        const headers = new Headers(this.#response.headers);
        headers.set('Location', this.#router.serializeUrl(target));
        this.#response.headers = headers;
        this.#response.status = 301;
        this.#response.statusText = 'Moved Permanently';
        return;
      }

      void this.#router.navigateByUrl(target, {replaceUrl: true});
    });
  }
}
