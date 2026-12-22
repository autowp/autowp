import type {Signal} from '@angular/core';
import type {Item} from '@grpc/spec.pb';
import type {CatalogueListItem} from '@utils/list-item/catalogue-item-card';

import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemsRequest,
  ItemType,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
  PreviewPicturesRequest,
} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {CatalogueItemCard, cataloguePreviews} from '@utils/list-item/catalogue-item-card';
import {errorMessage} from 'app/grpc';
import {map} from 'rxjs';

import {Paginator} from '../paginator/paginator/paginator';
import {CutawayNav} from './cutaway-nav';

type Section = 'authors' | 'brands';

@Component({
  selector: 'app-cutaway-list',
  imports: [CutawayNav, RouterLink, Paginator, CatalogueItemCard],
  templateUrl: './cutaway-list.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CutawayList {
  readonly list = input.required<ReturnType<typeof cutawayItems>>();
  protected readonly errorMessage = errorMessage;
}

export function cutawayItems(section: Section, currentPage: Signal<number>) {
  const itemsClient = inject(ItemsClient);
  const languageService = inject(LanguageService);
  const authors = section === 'authors';
  const resource = rxResource({
    id: 'cutaway-' + section,
    params: () => currentPage(),
    stream: ({params: page}) =>
      itemsClient
        .list(
          new ItemsRequest({
            fields: new ItemFields({
              descendantPicturesCount: !authors,
              description: true,
              hasText: true,
              nameDefault: true,
              nameHtml: true,
              previewPictures: new PreviewPicturesRequest({
                onlyExactlyPictures: authors,
                pictures: new PicturesRequest({
                  options: new PictureListOptions({
                    pictureItem: authors
                      ? new PictureItemListOptions({
                          pictureItemByPictureId: cutawayContent(),
                          typeId: PictureItemType.PICTURE_ITEM_AUTHOR,
                        })
                      : cutawayContent(),
                    status: PictureStatus.PICTURE_STATUS_ACCEPTED,
                  }),
                }),
              }),
            }),
            language: languageService.language,
            limit: 12,
            options: authors ? authorOptions() : brandOptions(),
            order: ItemsRequest.Order.AGE,
            page,
          }),
        )
        .pipe(
          map((response) => ({
            items: (response.items ?? []).map((item) => cutawayItem(item, authors)),
            paginator: response.paginator,
          })),
        ),
  });
  return {section, resource};
}

function cutawayContent() {
  return new PictureItemListOptions({perspectiveId: 9, typeId: PictureItemType.PICTURE_ITEM_CONTENT});
}

function authorOptions() {
  return new ItemListOptions({
    pictureItems: new PictureItemListOptions({
      pictures: new PictureListOptions({
        pictureItem: cutawayContent(),
        status: PictureStatus.PICTURE_STATUS_ACCEPTED,
      }),
      typeId: PictureItemType.PICTURE_ITEM_AUTHOR,
    }),
    typeId: ItemType.ITEM_TYPE_PERSON,
  });
}

function brandOptions() {
  return new ItemListOptions({
    descendant: new ItemParentCacheListOptions({
      pictureItemsByItemId: new PictureItemListOptions({
        perspectiveId: 9,
        pictures: new PictureListOptions({
          status: PictureStatus.PICTURE_STATUS_ACCEPTED,
        }),
        typeId: PictureItemType.PICTURE_ITEM_CONTENT,
      }),
    }),
    typeId: ItemType.ITEM_TYPE_BRAND,
  });
}

function cutawayItem(item: Item, authors: boolean): CatalogueListItem {
  const itemRouterLink = authors ? ['/persons', item.id] : ['/cutaway/brands', item.catname];
  return {
    acceptedPicturesCount: undefined,
    canEditSpecs: !authors && item.canEditSpecs,
    childsCounts: null,
    description: item.description,
    design: undefined,
    details: {
      count: authors ? 0 : item.descendantPicturesCount,
      routerLink: itemRouterLink,
    },
    hasText: item.hasText,
    id: item.id,
    itemTypeId: item.itemTypeId,
    nameDefault: item.nameDefault,
    nameHtml: item.nameHtml,
    picturesRouterLink: itemRouterLink,
    previewPictures: cataloguePreviews(item.previewPictures, authors ? [...itemRouterLink, 'author'] : undefined),
    produced: undefined,
    producedExactly: null,
    specsRouterLink: null,
  };
}
