import type {Signal} from '@angular/core';
import type {BrandVehicleType, Item, Pages} from '@grpc/spec.pb';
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
} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {cataloguePreviews} from '@utils/list-item/catalogue-item-card';
import {map, of} from 'rxjs';

import type {createCatalogueBrand} from './catalogue-brand';

import {convertChildsCounts} from './catalogue-service';

export function cataloguePreviewRequest(): PreviewPicturesRequest {
  return new PreviewPicturesRequest({
    pictures: new PicturesRequest({
      options: new PictureListOptions({
        pictureItem: new PictureItemListOptions({typeId: PictureItemType.PICTURE_ITEM_CONTENT}),
        status: PictureStatus.PICTURE_STATUS_ACCEPTED,
      }),
    }),
  });
}

interface VehicleFilter {
  catname: Signal<null | string>;
  current: Signal<BrandVehicleType | undefined>;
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
              childsCounts: true,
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
              previewPictures: cataloguePreviewRequest(),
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
            items: (response.items ?? []).map((item) =>
              catalogueListItem(item, vehicleFilter ? 'vehicles' : 'concepts'),
            ),
            paginator: response.paginator,
          })),
        );
    },
  });
}

export function catalogueListItem(item: Item, mode: 'concepts' | 'factory' | 'vehicles'): CatalogueListItem {
  const cars = mode === 'vehicles';
  const factoryRoute = mode === 'factory' && item.route.length ? [...item.route, 'specifications'] : null;
  const specsRoute = cars ? item.specsRoute : factoryRoute;
  return {
    acceptedPicturesCount: item.acceptedPicturesCount,
    canEditSpecs: item.canEditSpecs,
    categories: mode === 'factory' ? undefined : item.categories,
    childsCounts: mode !== 'factory' && item.childsCounts ? convertChildsCounts(item.childsCounts) : null,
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
    previewPictures: cataloguePreviews(item.previewPictures, [...item.route, 'pictures']),
    produced: item.produced?.value,
    producedExactly: item.producedExactly,
    specsRouterLink: item.hasSpecs || item.hasChildSpecs ? specsRoute : null,
    twinsGroups: item.twins,
  };
}
