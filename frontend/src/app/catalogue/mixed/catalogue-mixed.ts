import type {Pages, Picture} from '@grpc/spec.pb';
import type {RouteParam} from '@utils/route-param';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, effect, inject, input} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  PictureFields,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {createCatalogueBrand} from 'app/catalogue/catalogue-brand';
import {errorMessage} from 'app/grpc';
import {map, of} from 'rxjs';

import type {BrandPerspectivePageData} from '../catalogue.module';

import {chunkBy} from '../../chunk';
import {Paginator} from '../../paginator/paginator/paginator';
import {Thumbnail} from '../../thumbnail/thumbnail/thumbnail';

@Component({
  selector: 'app-catalogue-mixed',
  imports: [RouterLink, Paginator, Thumbnail],
  templateUrl: './catalogue-mixed.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueMixed {
  readonly #authenticated = inject(AuthService).authenticated;
  readonly #pageEnv = inject(PageEnvService);
  readonly #route = inject(ActivatedRoute);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);

  // Static per-route config (mixed/other/logotypes each declare their own `data`), not a resolver
  // that changes without a fresh component instance, so requireSync is safe here.
  protected readonly data = toSignal(this.#route.data as Observable<BrandPerspectivePageData>, {requireSync: true});

  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });

  readonly #brand = createCatalogueBrand('mixed', this.data().catname);
  protected readonly brandResource = this.#brand.brandResource;
  protected readonly brandData = this.#brand.brandData;

  protected readonly picturesResource = rxResource({
    id: `catalogue-mixed-pictures-${this.data().catname}-${this.#brand.catname() ?? ''}${this.#authenticated() ? '-auth' : ''}`,
    params: () => authenticatedParams(this.#authenticated(), {brand: this.brandData(), page: this.page()}),
    stream: ({
      params: {brand, page},
    }): Observable<undefined | {paginator: Pages | undefined; pictures: Picture[][]}> => {
      if (!brand) {
        return of(undefined);
      }

      const data = this.data();

      return this.#picturesClient
        .getPictures(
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
                excludePerspectiveId: data.perspective_exclude_id ?? undefined,
                itemId: brand.id,
                typeId: PictureItemType.PICTURE_ITEM_CONTENT,
                perspectiveId: data.perspective_id,
              }),
              status: PictureStatus.PICTURE_STATUS_ACCEPTED,
            }),
            order: PicturesRequest.Order.ORDER_RESOLUTION_DESC,
            page,
            paginator: true,
          }),
        )
        .pipe(
          map((response) => ({
            paginator: response.paginator,
            pictures: chunkBy(response.items ?? [], 4),
          })),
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
        pageId: this.data().page_id,
        title: this.data().title,
      });
    });
  }
}
