import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {
  ItemLinkListOptions,
  ItemLinksRequest,
  PictureFields,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/spec.pb';
import {ItemsClient, PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {RemarkModule} from 'ngx-remark';
import {map} from 'rxjs';

import {Paginator} from '../../../paginator/paginator/paginator';
import {Thumbnail} from '../../../thumbnail/thumbnail/thumbnail';
import {PersonsPerson} from '../persons-person';

function parsePage(value: RouteParam): number {
  const page = Number(Array.isArray(value) ? value[0] : value);
  return Number.isInteger(page) && page > 0 && page <= 2147483647 ? page : 1;
}

@Component({
  selector: 'app-persons-person-info',
  imports: [ResourceStatus, Paginator, Thumbnail, RemarkModule],
  templateUrl: './persons-person-info.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PersonsPersonInfo {
  readonly #itemsClient = inject(ItemsClient);
  readonly #auth = inject(AuthService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);

  protected readonly itemData = inject(PersonsPerson).itemData;
  readonly #itemID = computed(() => this.itemData()?.id);

  readonly author_page = input(1, {transform: parsePage});
  readonly content_page = input(1, {transform: parsePage});

  protected readonly linksResource = rxResource({
    id: `persons-person-info-links-${this.#itemID() ?? ''}`,
    params: () => this.#itemID(),
    stream: ({params: itemID}) =>
      this.#itemsClient
        .getItemLinks(new ItemLinksRequest({options: new ItemLinkListOptions({itemId: itemID})}))
        .pipe(map((response) => response.items ?? [])),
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
