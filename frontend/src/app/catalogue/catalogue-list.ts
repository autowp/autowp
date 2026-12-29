import type {Signal} from '@angular/core';
import type {BrandVehicleType, Item, Pages} from '@grpc/models';
import type {CatalogueListItem} from '@utils/list-item/catalogue-item-card';
import type {Observable} from 'rxjs';

import {inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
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
} from '@grpc/models';
import {AuthService} from '@services/auth-service';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {cataloguePreviews} from '@utils/list-item/catalogue-item-card';
import {map, of} from 'rxjs';

import type {createCatalogueBrand} from './catalogue-brand';

import {convertChildsCounts} from './catalogue-service';

export function cataloguePreviewRequest(): PreviewPicturesRequest {
  return PreviewPicturesRequest.create({
    pictures: PicturesRequest.create({
      options: PictureListOptions.create({
        pictureItem: PictureItemListOptions.create({typeId: PictureItemType.PICTURE_ITEM_CONTENT}),
        status: PictureStatus.PICTURE_STATUS_ACCEPTED,
      }),
    }),
  });
}

interface VehicleFilter {
  catname: Signal<null | string>;
  current: Signal<Pick<BrandVehicleType, 'id'> | undefined>;
}

export function createCatalogueList(
  brandState: ReturnType<typeof createCatalogueBrand>,
  pageNumber: Signal<number>,
  vehicleFilter?: VehicleFilter,
) {
  const itemsApi = inject(ItemsApi);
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
      const currentVehicleType = vehicleFilter?.current();
      if (vehicleFilter?.catname() && !currentVehicleType) return undefined;
      return {
        authenticated: authenticated(),
        brand: brandData(),
        currentVehicleType,
        page: pageNumber(),
      };
    },
    stream: ({
      params: {brand, currentVehicleType, page},
    }): Observable<undefined | {items: CatalogueListItem[]; paginator: null | Pages}> => {
      if (!brand) {
        return of(undefined);
      }

      return itemsApi
        .list(
          ItemsRequest.create({
            fields: ItemFields.create({
              acceptedPicturesCount: true,
              canEditSpecs: true,
              categories: ItemsRequest.create({
                fields: ItemFields.create({nameHtml: true}),
              }),
              childsCount: true,
              childsCounts: true,
              description: true,
              design: true,
              engineVehicles: ItemsRequest.create({
                fields: ItemFields.create({nameHtml: true, route: true}),
              }),
              hasChildSpecs: true,
              hasSpecs: true,
              hasText: true,
              nameDefault: true,
              nameHtml: true,
              previewPictures: cataloguePreviewRequest(),
              route: true,
              routeBrandId: brand.id,
              twins: ItemsRequest.create(),
            }),
            language: languageService.language,
            limit: 7,
            options: ItemListOptions.create({
              ancestor: ItemParentCacheListOptions.create({parentId: brand.id}),

              ...(vehicleFilter
                ? {
                    dateful: true,
                    itemVehicleType: currentVehicleType
                      ? ItemVehicleTypeListOptions.create({vehicleTypeId: String(currentVehicleType.id)})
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
            items: response.items.map((item) => catalogueListItem(item, vehicleFilter ? 'vehicles' : 'concepts')),
            paginator: response.paginator,
          })),
        );
    },
  });
}

export function catalogueListItem(item: Item, mode: 'concepts' | 'factory' | 'vehicles'): CatalogueListItem {
  const route = item.route.length ? item.route : null;
  const pictures = route?.concat('pictures');
  return {
    acceptedPicturesCount: item.acceptedPicturesCount,
    canEditSpecs: item.canEditSpecs,
    categories: mode === 'factory' ? undefined : item.categories,
    childsCounts: mode !== 'factory' ? convertChildsCounts(item.childsCounts) : null,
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
    picturesRouterLink: pictures ?? null,
    previewPictures: cataloguePreviews(item.previewPictures, pictures),
    produced: item.produced,
    producedExactly: item.producedExactly,
    specsRouterLink: route && (item.hasSpecs || item.hasChildSpecs) ? route.concat('specifications') : null,
    twinsGroups: item.twins,
  };
}
