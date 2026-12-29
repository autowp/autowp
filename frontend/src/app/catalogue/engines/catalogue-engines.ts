import type {Pages} from '@grpc/models';
import type {CatalogueListItem} from '@utils/list-item/catalogue-item-card';
import type {RouteParam} from '@utils/route-param';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {
  ItemFields,
  ItemListOptions,
  ItemParentFields,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemsRequest,
  ItemType,
} from '@grpc/models';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {ItemParentsApi} from '@services/item-parents-api';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {cataloguePreviews} from '@utils/list-item/catalogue-item-card';
import {pageNumber} from '@utils/route-param';
import {createCatalogueBrand} from 'app/catalogue/catalogue-brand';
import {map, of} from 'rxjs';

import {cataloguePreviewRequest} from '../catalogue-list';
import {CatalogueSection} from '../catalogue-section';
import {convertChildsCounts} from '../catalogue-service';

@Component({
  selector: 'app-catalogue-engines',
  imports: [CatalogueSection],
  templateUrl: './catalogue-engines.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueEngines {
  readonly #authenticated = inject(AuthService).authenticated;
  readonly #pageEnv = inject(PageEnvService);
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #languageService = inject(LanguageService);

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  readonly #brand = createCatalogueBrand('engines');
  protected readonly brandResource = this.#brand.brandResource;
  protected readonly brandData = this.#brand.brandData;

  protected readonly title = computed<string | undefined>(() => {
    const brand = this.brandData();
    return brand ? $localize`${brand.nameOnly} Engines` : undefined;
  });

  protected readonly dataResource = rxResource({
    id: `catalogue-engines-data-${this.#brand.catname() ?? ''}${this.#authenticated() ? '-auth' : ''}`,
    params: () => authenticatedParams(this.#authenticated(), {brand: this.brandData(), page: this.page()}),
    stream: ({
      params: {brand, page},
    }): Observable<undefined | {items: CatalogueListItem[]; paginator: null | Pages}> => {
      if (!brand) {
        return of(undefined);
      }

      return this.#parentsApi
        .getItemParents(
          ItemParentsRequest.create({
            fields: ItemParentFields.create({
              item: ItemFields.create({
                acceptedPicturesCount: true,
                canEditSpecs: true,
                categories: ItemsRequest.create({
                  fields: ItemFields.create({nameHtml: true}),
                }),
                childsCount: true,
                childsCounts: true,
                description: true,
                engineVehicles: ItemsRequest.create({
                  fields: ItemFields.create({nameHtml: true, route: true}),
                }),
                hasChildSpecs: true,
                hasText: true,
                nameDefault: true,
                nameHtml: true,
                previewPictures: cataloguePreviewRequest(),
                hasSpecs: true,
                twins: ItemsRequest.create(),
              }),
            }),
            language: this.#languageService.language,
            limit: 7,
            options: ItemParentListOptions.create({
              item: ItemListOptions.create({
                typeId: ItemType.ITEM_TYPE_ENGINE,
              }),
              parentId: brand.id,
            }),
            order: ItemParentsRequest.Order.AUTO,
            page,
          }),
        )
        .pipe(
          map((response) => {
            const items: CatalogueListItem[] = response.items.map((item): CatalogueListItem => {
              const routerLink = ['/', brand.catname, item.catname];

              return {
                acceptedPicturesCount: item.item?.acceptedPicturesCount,
                canEditSpecs: !!item.item?.canEditSpecs,
                categories: item.item?.categories ?? undefined,
                childsCounts: item.item?.childsCounts ? convertChildsCounts(item.item.childsCounts) : null,
                description: item.item?.description ?? null,
                design: undefined,
                details: {
                  count: item.item?.childsCount ?? 0,
                  routerLink,
                },
                engineVehicles: item.item?.engineVehicles,
                hasText: !!item.item?.hasText,
                id: item.item?.id ?? '',
                itemTypeId: item.item?.itemTypeId ?? ItemType.ITEM_TYPE_UNKNOWN,
                nameDefault: item.item?.nameDefault ?? '',
                nameHtml: item.item?.nameHtml ?? '',
                picturesRouterLink: routerLink.concat(['pictures']),
                previewPictures: cataloguePreviews(item.item?.previewPictures, [...routerLink, 'pictures']),
                produced: item.item?.produced,
                producedExactly: item.item?.producedExactly ?? null,
                twinsGroups: item.item?.twins,
                specsRouterLink:
                  item.item?.hasSpecs || item.item?.hasChildSpecs ? routerLink.concat(['specifications']) : null,
              };
            });

            return {
              items,
              paginator: response.paginator,
            };
          }),
        );
    },
  });

  constructor() {
    effect(() => {
      const title = this.title();
      if (title === undefined) {
        return;
      }

      this.#pageEnv.set({
        pageId: PageId.CATALOGUE_ENGINES,
        title,
      });
    });
  }
}
