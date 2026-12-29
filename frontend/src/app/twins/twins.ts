import type {Item, ItemParent} from '@grpc/models';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemParentFields,
  ItemParentsRequest,
  ItemsRequest,
  ItemType,
  PictureFields,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/models';
import {authenticatedParams, AuthService, Role} from '@services/auth-service';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {isNotFoundError, notFoundError} from 'app/api-error';
import {map, of, switchMap} from 'rxjs';

import {chunkBy} from '../chunk';
import {Paginator} from '../paginator/paginator/paginator';
interface ChunkedGroup {
  childs: ItemParent[][];
  hasMoreImages: boolean;
  item: Item;
}

@Component({
  selector: 'app-twins',
  imports: [ResourceStatus, RouterLink, Paginator],
  templateUrl: './twins.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Twins {
  readonly #notFound = inject(NotFoundService);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #auth = inject(AuthService);
  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);

  protected readonly canEdit = this.#auth.hasRole(Role.CARS_MODER);

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  protected readonly currentBrandCatname = toSignal(this.#route.paramMap.pipe(map((params) => params.get('brand'))), {
    requireSync: true,
  });

  protected readonly brandResource = rxResource({
    id: `twins-brand-${this.currentBrandCatname() ?? ''}`,
    params: () => this.currentBrandCatname(),
    stream: ({params: brand}) => {
      if (!brand) {
        return of(null);
      }

      return this.#itemsApi
        .list(
          ItemsRequest.create({
            fields: ItemFields.create({
              nameOnly: true,
            }),
            language: this.#languageService.language,
            limit: 1,
            skipPaginator: true,
            options: ItemListOptions.create({
              catname: brand,
              typeId: ItemType.ITEM_TYPE_BRAND,
            }),
          }),
        )
        .pipe(switchMap(({items}) => (items[0] ? of(items[0]) : notFoundError())));
    },
  });

  protected readonly brandData = computed(() =>
    this.brandResource.hasValue() ? this.brandResource.value() : undefined,
  );

  protected readonly dataResource = rxResource({
    id: `twins-data-${this.currentBrandCatname() ?? ''}${this.#auth.authenticated() ? '-auth' : ''}`,
    params: () => {
      const brand = this.brandData();

      return brand === undefined
        ? undefined
        : authenticatedParams(this.#auth.authenticated(), {brand, page: this.page()});
    },
    stream: ({params: {brand, page}}) =>
      this.#itemsApi.list(
        ItemsRequest.create({
          fields: ItemFields.create({
            acceptedPicturesCount: true,
            acceptedPicturesContentOnly: true,
            commentsCount: true,
            hasChildSpecs: true,
            itemParentChilds: ItemParentsRequest.create({
              fields: ItemParentFields.create({
                childDescendantPictures: PicturesRequest.create({
                  fields: PictureFields.create({
                    nameText: true,
                    thumbMedium: true,
                  }),
                  limit: 1,
                  options: PictureListOptions.create({
                    pictureItem: PictureItemListOptions.create({typeId: PictureItemType.PICTURE_ITEM_CONTENT}),
                    status: PictureStatus.PICTURE_STATUS_ACCEPTED,
                  }),
                  order: PicturesRequest.Order.ORDER_FRONT_PERSPECTIVES,
                }),
                item: ItemFields.create({
                  nameHtml: true,
                }),
              }),
            }),
            nameHtml: true,
            nameText: true,
          }),
          language: this.#languageService.language,
          limit: 20,
          options: ItemListOptions.create({
            descendant: brand
              ? ItemParentCacheListOptions.create({
                  itemParentCacheAncestorByItemId: ItemParentCacheListOptions.create({
                    parentId: brand.id,
                  }),
                })
              : undefined,
            typeId: ItemType.ITEM_TYPE_TWINS,
          }),
          page,
        }),
      ),
  });

  protected readonly data = computed(() => {
    const response = this.dataResource.hasValue() ? this.dataResource.value() : undefined;
    if (!response) {
      return null;
    }

    return {
      groups: response.items.map((group): ChunkedGroup => ({
        childs: chunkBy(group.itemParentChilds?.items ?? [], 4),
        hasMoreImages: Twins.hasMoreImages(group),
        item: group,
      })),
      paginator: response.paginator,
    };
  });

  constructor() {
    effect(() => {
      if (isNotFoundError(this.brandResource.error())) {
        this.#notFound.report();
        return;
      }

      const brand = this.brandData();
      if (brand === undefined) {
        return;
      }

      if (brand) {
        this.#pageEnv.set({
          pageId: PageId.TWINS_BRAND,
          title: brand.nameOnly,
        });
      } else {
        this.#pageEnv.set({pageId: PageId.TWINS});
      }
    });
  }

  private static hasMoreImages(group: Item): boolean {
    const shown = new Set<string>();
    for (const itemParent of group.itemParentChilds?.items ?? []) {
      const picture = itemParent.childDescendantPictures?.items[0];
      if (picture?.thumbMedium) {
        shown.add(picture.id);
      }
    }
    return group.acceptedPicturesCount > shown.size;
  }
}
