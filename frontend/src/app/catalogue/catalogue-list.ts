import type {Signal} from '@angular/core';
import type {BrandVehicleType, Item, Pages} from '@grpc/spec.pb';
import type {CatalogueListItem, CatalogueListItemPicture} from '@utils/list-item/catalogue-item-card';
import type {Observable} from 'rxjs';

import {computed, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemsRequest,
  ItemType,
  ItemVehicleTypeListOptions,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
  PreviewPicturesRequest,
} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {isNotFoundError, notFoundError} from 'app/grpc';
import {map, of, switchMap} from 'rxjs';

import {convertChildsCounts} from './catalogue-service';

interface VehicleFilter {
  catname: Signal<null | string>;
  current: Signal<BrandVehicleType | undefined>;
}

export function createCatalogueBrand(section: 'cars' | 'concepts') {
  const route = inject(ActivatedRoute);
  const notFound = inject(NotFoundService);
  const itemsClient = inject(ItemsClient);
  const languageService = inject(LanguageService);
  const catname = toSignal(route.paramMap.pipe(map((params) => params.get('brand'))), {
    requireSync: true,
  });

  // Keep each brand's SSR data separate during navigation before hydration finishes.
  const brandResource = rxResource({
    id: `catalogue-${section}-brand-${catname() ?? ''}`,
    params: () => catname(),
    stream: ({params: name}): Observable<Item> => {
      if (!name) {
        return notFoundError();
      }
      return itemsClient
        .list(
          new ItemsRequest({
            fields: new ItemFields({
              nameHtml: true,
              nameOnly: true,
            }),
            language: languageService.language,
            limit: 1,
            options: new ItemListOptions({
              catname: name,
            }),
          }),
        )
        .pipe(
          switchMap((response) => {
            const first = response.items?.[0];
            if (!first) {
              return notFoundError();
            }
            return of(first);
          }),
        );
    },
  });

  effect(() => {
    if (isNotFoundError(brandResource.error())) notFound.report();
  });
  const brandData = computed(() => (brandResource.hasValue() ? brandResource.value() : undefined));
  return {brandData, brandResource, catname};
}

export function createCatalogueList(
  brandState: ReturnType<typeof createCatalogueBrand>,
  pageNumber: Signal<number>,
  vehicleFilter?: VehicleFilter,
) {
  const itemsClient = inject(ItemsClient);
  const languageService = inject(LanguageService);
  const authenticated = inject(AuthService).authenticated;
  const {brandData, catname} = brandState;
  // The vehicle type distinguishes sibling routes. canEditSpecs depends on authentication.
  const key = vehicleFilter
    ? 'catalogue-cars-result-' + (catname() ?? '') + '-' + (vehicleFilter.catname() ?? '')
    : 'catalogue-concepts-data-' + (catname() ?? '');
  return rxResource({
    id: key + (authenticated() ? '-auth' : ''),
    params: () => {
      if (authenticated() === undefined) return undefined;
      return {
        authenticated: authenticated(),
        brand: brandData(),
        currentVehicleType: vehicleFilter?.current(),
        page: pageNumber(),
      };
    },
    stream: ({
      params: {brand, currentVehicleType, page},
    }): Observable<undefined | {items: CatalogueListItem[]; paginator: Pages | undefined}> => {
      if (!brand) {
        return of(undefined);
      }

      return itemsClient
        .list(
          new ItemsRequest({
            fields: new ItemFields({
              acceptedPicturesCount: true,
              canEditSpecs: true,
              categories: new ItemsRequest({
                fields: new ItemFields({nameHtml: true}),
              }),
              childsCount: true,
              description: true,
              design: true,
              engineVehicles: new ItemsRequest({
                fields: new ItemFields({nameHtml: true, route: true}),
              }),
              hasChildSpecs: !!vehicleFilter,
              hasSpecs: !!vehicleFilter,
              hasText: true,
              nameDefault: true,
              nameHtml: true,
              previewPictures: new PreviewPicturesRequest({
                pictures: new PicturesRequest({
                  options: new PictureListOptions({
                    pictureItem: new PictureItemListOptions({typeId: PictureItemType.PICTURE_ITEM_CONTENT}),
                    status: PictureStatus.PICTURE_STATUS_ACCEPTED,
                  }),
                }),
              }),
              route: true,
              routeBrandId: brand.id,
              specsRoute: true,
              twins: new ItemsRequest(),
            }),
            language: languageService.language,
            limit: 7,
            options: new ItemListOptions({
              ancestor: new ItemParentCacheListOptions({parentId: brand.id}),

              ...(vehicleFilter
                ? {
                    dateful: true,
                    itemVehicleType: currentVehicleType
                      ? new ItemVehicleTypeListOptions({vehicleTypeId: String(currentVehicleType.id)})
                      : undefined,
                    typeId: ItemType.ITEM_TYPE_VEHICLE,
                  }
                : {isConcept: true, isNotConceptInherited: true}),
            }),
            order: ItemsRequest.Order.AGE,
            page,
          }),
        )
        .pipe(
          map((response) => ({
            items: (response.items ?? []).map((item) => catalogueListItem(item, !!vehicleFilter)),
            paginator: response.paginator,
          })),
        );
    },
  });
}

function catalogueListItem(item: Item, cars: boolean): CatalogueListItem {
  const largeFormat = !!item.previewPictures?.largeFormat;

  const pictures: CatalogueListItemPicture[] = (item.previewPictures?.pictures ?? []).map((picture, idx) => {
    let thumb = null;
    if (picture.picture) {
      thumb = largeFormat && idx === 0 ? picture.picture.thumbLarge : picture.picture.thumbMedium;
    }
    return {
      picture: picture.picture ?? null,
      routerLink: picture.picture ? item.route.concat(['pictures', picture.picture.identity]) : [],
      thumb,
    };
  });

  return {
    acceptedPicturesCount: item.acceptedPicturesCount,
    canEditSpecs: item.canEditSpecs,
    categories: item.categories,
    childsCounts: cars && item.childsCounts ? convertChildsCounts(item.childsCounts) : null,
    description: item.description,
    design: item.design,
    details: {
      count: item.childsCount,
      routerLink: item.route,
    },
    engineVehicles: item.engineVehicles,
    hasText: item.hasText,
    id: item.id,
    itemTypeId: item.itemTypeId,
    nameDefault: item.nameDefault,
    nameHtml: item.nameHtml,
    picturesRouterLink: item.route.length ? item.route.concat(['pictures']) : null,
    previewPictures: {
      largeFormat,
      pictures,
    },
    produced: item.produced?.value,
    producedExactly: item.producedExactly,
    specsRouterLink: cars && (item.hasSpecs || item.hasChildSpecs) ? item.specsRoute : null,
  };
}
