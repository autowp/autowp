import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {
  PictureFields,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/models';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {CatalogueDetailsApi} from '@services/catalogue-details-api';
import {LanguageService} from '@services/language';
import {PicturesApi} from '@services/pictures-api';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {RemarkModule} from 'ngx-remark';
import {map} from 'rxjs';

import {Paginator} from '../../../paginator/paginator/paginator';
import {Thumbnail} from '../../../thumbnail/thumbnail/thumbnail';
import {PersonsPerson} from '../persons-person';

@Component({
  selector: 'app-persons-person-info',
  imports: [ResourceStatus, Paginator, Thumbnail, RemarkModule],
  templateUrl: './persons-person-info.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PersonsPersonInfo {
  readonly #details = inject(CatalogueDetailsApi);

  readonly #auth = inject(AuthService);
  readonly #picturesApi = inject(PicturesApi);
  readonly #languageService = inject(LanguageService);

  protected readonly itemData = inject(PersonsPerson).itemData;
  readonly #itemID = computed(() => this.itemData()?.id);

  readonly author_page = input<number, RouteParam>(1, {transform: pageNumber});
  readonly content_page = input<number, RouteParam>(1, {transform: pageNumber});

  protected readonly linksResource = rxResource({
    id: `persons-person-info-links-${this.#itemID() ?? ''}`,
    params: () => this.#itemID(),
    stream: ({params: itemID}) => this.#details.links({itemId: itemID}).pipe(map((response) => response.items)),
  });

  protected readonly sections = [
    {
      title: $localize`Photos by this person`,
      pageParam: 'author_page',
      prefix: ['author'],
      resource: this.createPicturesResource(PictureItemType.PICTURE_ITEM_AUTHOR, this.author_page),
    },
    {
      title: $localize`Photos of this person`,
      pageParam: 'content_page',
      prefix: [],
      resource: this.createPicturesResource(PictureItemType.PICTURE_ITEM_CONTENT, this.content_page),
    },
  ];

  private createPicturesResource(typeId: PictureItemType, currentPage: () => number) {
    const section = typeId === PictureItemType.PICTURE_ITEM_AUTHOR ? 'author' : 'content';
    return rxResource({
      id: `persons-person-info-${section}-pictures-${this.#itemID() ?? ''}${this.#auth.authenticated() ? '-auth' : ''}`,
      params: () => {
        const itemID = this.#itemID();
        return itemID ? authenticatedParams(this.#auth.authenticated(), {itemID, page: currentPage()}) : undefined;
      },
      stream: ({params: {itemID, page}}) =>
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
                itemId: itemID,
                typeId,
              }),
              status: PictureStatus.PICTURE_STATUS_ACCEPTED,
            }),
            order: PicturesRequest.Order.ORDER_LIKES,
            page,
            paginator: true,
          }),
        ),
    });
  }
}
