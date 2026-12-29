import type {Item} from '@grpc/models';

import {computed, inject, Service} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, NavigationEnd, Router} from '@angular/router';
import {
  ItemFields,
  ItemsRequest,
  ItemType,
  PathRequest,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
  PreviewPicturesRequest,
} from '@grpc/models';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {CatalogueDetailsApi} from '@services/catalogue-details-api';
import {LanguageService} from '@services/language';
import {distinctUntilChanged, filter, map, startWith} from 'rxjs';

interface SvcPathItem {
  item: Item;
  parentId: string;
  routerLink: string[];
}

@Service()
export class CategoriesService {
  readonly #languageService = inject(LanguageService);
  readonly #catalogue = inject(CatalogueDetailsApi);

  readonly #route = inject(ActivatedRoute);
  readonly #authenticated = inject(AuthService).authenticated;
  // Read the parent and child snapshots together. Media tabs share a path and skip the detailed leaf card.
  readonly #location = toSignal(
    inject(Router).events.pipe(
      filter((event) => event instanceof NavigationEnd),
      startWith(null),
      map(() => ({
        category: this.#route.snapshot.paramMap.get('category') ?? '',
        path: this.#route.snapshot.paramMap.get('path') ?? '',
        details: this.#route.snapshot.firstChild?.routeConfig?.path === '',
      })),
      distinctUntilChanged((a, b) => a.category === b.category && a.path === b.path && a.details === b.details),
    ),
    {requireSync: true},
  );
  readonly key = `${this.#location().category}/${this.#location().path}`;
  readonly resource = rxResource({
    id: `categories-category-data-${this.key}-${this.#location().details ? 'details' : 'media'}${this.#authenticated() ? '-auth' : ''}`,
    params: () => authenticatedParams(this.#authenticated(), this.#location()),
    stream: ({params}) =>
      this.#catalogue
        .getPath(
          PathRequest.create({
            catname: params.category,
            language: this.#languageService.language,
            path: params.path,
            leafFields: params.details ? categoryItemFields() : undefined,
          }),
        )
        .pipe(
          map((response) => {
            let category: Item | undefined = undefined;
            const path = response.path;
            for (const item of path) {
              if (item.item?.itemTypeId !== ItemType.ITEM_TYPE_CATEGORY) {
                break;
              }
              category = item.item;
            }

            let catname = '';
            const pathCatnames: string[] = [];
            const pathItems: SvcPathItem[] = [];
            for (const item of path) {
              if (item.item?.itemTypeId === ItemType.ITEM_TYPE_CATEGORY) {
                catname = item.item.catname;
              }
              if (item.item?.itemTypeId !== ItemType.ITEM_TYPE_CATEGORY) {
                pathCatnames.push(item.catname);
              }
              if (!item.item) continue;
              pathItems.push({
                item: item.item,
                parentId: item.parentId,
                routerLink: ['/category', catname].concat(pathCatnames),
              });
            }

            return {
              category,
              current: path.at(-1)?.item,
              pathCatnames,
              pathItems,
            };
          }),
        ),
  });
  readonly data = computed(() => (this.resource.hasValue() ? this.resource.value() : undefined));
}

export function categoryItemFields(): ItemFields {
  return ItemFields.create({
    acceptedPicturesCount: true,
    canEditSpecs: true,
    childsCount: true,
    description: true,
    design: true,
    engineVehicles: ItemsRequest.create({
      fields: ItemFields.create({nameHtml: true, route: true}),
    }),
    hasText: true,
    nameDefault: true,
    nameHtml: true,
    previewPictures: PreviewPicturesRequest.create({
      pictures: PicturesRequest.create({
        options: PictureListOptions.create({
          pictureItem: PictureItemListOptions.create({typeId: PictureItemType.PICTURE_ITEM_CONTENT}),
          status: PictureStatus.PICTURE_STATUS_ACCEPTED,
        }),
      }),
    }),
    twins: ItemsRequest.create(),
  });
}
