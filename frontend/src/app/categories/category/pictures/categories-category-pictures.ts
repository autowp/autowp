import type {Picture} from '@grpc/spec.pb';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, effect, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {PictureFields, PictureListOptions, PicturesRequest, PictureStatus} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {chunkBy} from 'app/chunk';
import {errorMessage} from 'app/grpc';
import {Paginator} from 'app/paginator/paginator/paginator';
import {itemContentPictures} from 'app/picture/picture-page-support';
import {Thumbnail} from 'app/thumbnail/thumbnail/thumbnail';
import {map, of} from 'rxjs';

import {CategoriesService} from '../../service';

interface PictureRoute {
  picture: Picture;
  route: string[];
}

@Component({
  selector: 'app-categories-category-pictures',
  imports: [Paginator, Thumbnail],
  templateUrl: './categories-category-pictures.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CategoriesCategoryPictures {
  readonly #authenticated = inject(AuthService).authenticated;
  readonly #pageEnv = inject(PageEnvService);

  readonly #categoriesService = inject(CategoriesService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);

  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });

  protected readonly categoryData = this.#categoriesService.data;

  protected readonly picturesResource = rxResource({
    id: `categories-category-pictures-${this.#categoriesService.key}${this.#authenticated() ? '-auth' : ''}`,
    params: () => authenticatedParams(this.#authenticated(), {categoryData: this.categoryData(), page: this.page()}),
    stream: ({params: {categoryData, page}}) => {
      if (!categoryData?.category || !categoryData.current) {
        return of(undefined);
      }
      const {category, current, pathCatnames} = categoryData;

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
            limit: 20,
            options: new PictureListOptions({
              pictureItem: itemContentPictures(current.id).pictureItem,
              status: PictureStatus.PICTURE_STATUS_ACCEPTED,
            }),
            order: PicturesRequest.Order.ORDER_PERSPECTIVES,
            page,
            paginator: true,
          }),
        )
        .pipe(
          map(({items, paginator}) => {
            const pics: PictureRoute[] = (items ?? []).map((pic) => ({
              picture: pic,
              route: ['/category', category.catname, ...pathCatnames, 'pictures', pic.identity],
            }));

            return {
              paginator,
              pictures: chunkBy(pics, 4),
            };
          }),
        );
    },
  });

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (this.picturesResource.hasValue()) {
        this.#pageEnv.set({pageId: PageId.CATEGORIES});
      }
    });
  }
}
