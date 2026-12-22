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
} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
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
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);

  readonly #brand = createCatalogueBrand('cutaway');
  protected readonly brandResource = this.#brand.brandResource;
  protected readonly brandData = this.#brand.brandData;

  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });

  protected readonly picturesResource = rxResource({
    id: `cutaway-brand-pictures-${this.#brand.catname() ?? ''}${this.#authenticated() ? '-auth' : ''}`,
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
