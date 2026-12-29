import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {
  ItemParentCacheListOptions,
  PictureFields,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/models';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PicturesApi} from '@services/pictures-api';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {createCatalogueBrand} from 'app/catalogue/catalogue-brand';

import {Paginator} from '../../../paginator/paginator/paginator';
import {Thumbnail} from '../../../thumbnail/thumbnail/thumbnail';
import {CutawayNav} from '../../cutaway-nav';

@Component({
  selector: 'app-cutaway',
  imports: [ResourceStatus, CutawayNav, RouterLink, Paginator, Thumbnail],
  templateUrl: './cutaway-brands-brand.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CutawayBrandsBrand {
  readonly #authenticated = inject(AuthService).authenticated;
  readonly #pageEnv = inject(PageEnvService);
  readonly #picturesApi = inject(PicturesApi);
  readonly #languageService = inject(LanguageService);

  readonly #brand = createCatalogueBrand('cutaway');
  protected readonly brandResource = this.#brand.brandResource;
  protected readonly brandData = this.#brand.brandData;

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  protected readonly picturesResource = rxResource({
    id: `cutaway-brand-pictures-${this.#brand.catname() ?? ''}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      const brand = this.brandData();

      return brand ? authenticatedParams(this.#authenticated(), {brandID: brand.id, page: this.page()}) : undefined;
    },
    stream: ({params}) =>
      this.#picturesApi.getPictures(
        PicturesRequest.create({
          fields: PictureFields.create({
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
          options: PictureListOptions.create({
            pictureItem: PictureItemListOptions.create({
              itemParentCacheAncestor: ItemParentCacheListOptions.create({parentId: params.brandID}),
              perspectiveId: 9,
              typeId: PictureItemType.PICTURE_ITEM_CONTENT,
            }),
            status: PictureStatus.PICTURE_STATUS_ACCEPTED,
          }),
          order: PicturesRequest.Order.ORDER_ACCEPT_DATETIME_DESC,
          page: params.page,
          paginator: true,
        }),
      ),
  });

  constructor() {
    this.#pageEnv.set({pageId: PageId.CUTAWAY});
  }
}
