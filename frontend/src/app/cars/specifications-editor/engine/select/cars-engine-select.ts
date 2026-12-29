import type {Item} from '@grpc/models';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {Router, RouterLink} from '@angular/router';
import {ItemFields, ItemListOptions, ItemParentCacheListOptions, ItemsRequest, ItemType} from '@grpc/models';
import {CatalogueDetailsApi} from '@services/catalogue-details-api';
import {ItemChildren} from '@services/item-children';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {firstValueFrom, map, of, switchMap, timer} from 'rxjs';

import {chunk} from '../../../../chunk';
import {Paginator} from '../../../../paginator/paginator/paginator';
import {ToastsService} from '../../../../toasts/toasts.service';
import {CarsSelectEngineTreeItem} from './tree-item/cars-select-engine-tree-item';

@Component({
  selector: 'app-cars-engine-select',
  imports: [RouterLink, CarsSelectEngineTreeItem, Paginator, ResourceStatus],
  templateUrl: './cars-engine-select.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CarsEngineSelect {
  readonly #children = inject(ItemChildren);
  readonly #catalogue = inject(CatalogueDetailsApi);
  readonly #itemsApi = inject(ItemsApi);
  readonly #destroyRef = inject(DestroyRef);
  readonly #router = inject(Router);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #languageService = inject(LanguageService);

  protected readonly saving = signal(false);
  readonly search = input('', {
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? '',
  });
  readonly itemID = input('', {
    // eslint-disable-next-line @angular-eslint/no-input-rename -- Preserve the public query parameter name.
    alias: 'item_id',
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? '',
  });
  readonly brandID = input('', {
    // eslint-disable-next-line @angular-eslint/no-input-rename -- Preserve the public query parameter name.
    alias: 'brand_id',
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? '',
  });
  readonly page = input<number, RouteParam>(1, {transform: pageNumber});
  readonly #searchTerm = computed(() => this.search().trim());

  protected readonly itemResource = rxResource({
    params: () => this.itemID() || null,
    stream: ({params: itemID}) => {
      if (!itemID) return of(undefined);
      return this.#itemsApi.item({
        fields: {nameText: true},
        id: itemID,
        language: this.#languageService.language,
      });
    },
  });
  protected readonly item = computed(() => (this.itemResource.hasValue() ? this.itemResource.value() : undefined));

  protected readonly itemsResource = rxResource({
    params: () => this.brandID() || undefined,
    stream: ({params: brandID}) =>
      this.#children.list(brandID, ItemListOptions.create({typeId: ItemType.ITEM_TYPE_ENGINE})),
  });
  protected readonly items = computed(() => (this.itemsResource.hasValue() ? this.itemsResource.value() : undefined));

  protected readonly brandsResource = rxResource({
    params: () => (this.brandID() ? undefined : {search: this.#searchTerm(), page: this.page()}),
    stream: ({params: {search, page}}) => {
      // A new search or selecting a brand cancels the timer before an obsolete request starts.
      return timer(50).pipe(
        switchMap(() =>
          this.#itemsApi.list(
            ItemsRequest.create({
              fields: ItemFields.create({nameOnly: true}),
              language: this.#languageService.language,
              limit: 500,
              page,
              options: ItemListOptions.create({
                descendant: ItemParentCacheListOptions.create({
                  itemsByItemId: ItemListOptions.create({
                    typeId: ItemType.ITEM_TYPE_ENGINE,
                  }),
                }),
                name: search ? '%' + search + '%' : undefined,
                typeId: ItemType.ITEM_TYPE_BRAND,
              }),
              order: ItemsRequest.Order.NAME,
            }),
          ),
        ),
        map((response) => ({items: chunk<Item>(response.items, 6), paginator: response.paginator})),
      );
    },
  });
  protected readonly brands = computed(() =>
    this.brandsResource.hasValue() ? this.brandsResource.value() : undefined,
  );

  constructor() {
    effect(() => {
      const item = this.item();
      if (item)
        this.#pageEnv.set({pageId: PageId.SPECIFICATIONS_EDITOR, title: $localize`Specs editor of ${item.nameText}`});
    });
  }

  protected searchBrands(search: string): void {
    void this.#router.navigate([], {
      queryParams: {search: search || null, page: null},
      queryParamsHandling: 'merge',
      replaceUrl: true,
    });
  }

  protected async selectEngine(itemID: string, engineId: string): Promise<void> {
    if (this.saving()) return;
    this.saving.set(true);
    try {
      await firstValueFrom(this.#catalogue.updateItem(itemID, {engineInherit: false, engineItemId: engineId}));
      if (!this.#destroyRef.destroyed && this.itemID() === itemID) {
        await this.#router.navigate(['/cars/specifications-editor'], {
          queryParams: {item_id: itemID, tab: 'engine'},
        });
      }
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      this.saving.set(false);
    }
  }
}
