import type {OnInit} from '@angular/core';

import {ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, signal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, Router, RouterLink} from '@angular/router';
import {ItemFields, ItemRequest, ItemType} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {ItemParentsApi} from '@services/item-parents-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {validID} from '@utils/route-param';
import {isNotFoundError, notFoundError} from 'app/grpc';
import {firstValueFrom, map} from 'rxjs';

import {ToastsService} from '../../../../toasts/toasts.service';
import {ModerItemsItemSelectParentBrands} from './brands/moder-items-item-select-parent-brands';
import {ModerItemsItemSelectParentCatalogue} from './catalogue/moder-items-item-select-parent-catalogue';
import {ModerItemsItemSelectParentCategories} from './categories/moder-items-item-select-parent-categories';
import {ModerItemsItemSelectParentFactories} from './factories/moder-items-item-select-parent-factories';
import {ModerItemsItemSelectParentTwins} from './twins/moder-items-item-select-parent-twins';

@Component({
  selector: 'app-moder-items-item-select-parent',
  imports: [
    RouterLink,
    ModerItemsItemSelectParentCatalogue,
    ModerItemsItemSelectParentBrands,
    ModerItemsItemSelectParentCategories,
    ModerItemsItemSelectParentTwins,
    ModerItemsItemSelectParentFactories,
    ResourceStatus,
  ],
  templateUrl: './moder-items-item-select-parent.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemSelectParent implements OnInit {
  readonly #router = inject(Router);
  readonly #notFound = inject(NotFoundService);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  readonly #destroy = inject(DestroyRef);
  protected readonly busy = signal(false);
  readonly #id = toSignal(this.#route.paramMap.pipe(map((params) => params.get('id') ?? '')), {requireSync: true});
  readonly #brand = toSignal(this.#route.queryParamMap.pipe(map((params) => params.get('brand_id'))), {
    requireSync: true,
  });
  readonly #tab = toSignal(this.#route.queryParamMap.pipe(map((params) => params.get('tab'))), {requireSync: true});
  protected readonly resource = rxResource({
    params: () => this.#id(),
    stream: ({params: id}) =>
      !validID(id)
        ? notFoundError()
        : this.#itemsClient.item(
            new ItemRequest({
              id,
              language: this.#languageService.language,
              fields: new ItemFields({nameHtml: true, nameText: true}),
            }),
          ),
  });
  protected readonly item = computed(() => (this.resource.hasValue() ? this.resource.value() : undefined));
  protected readonly tabs = computed(() => {
    const type = this.item()?.itemTypeId ?? ItemType.ITEM_TYPE_UNKNOWN;
    const factory = [ItemType.ITEM_TYPE_ENGINE, ItemType.ITEM_TYPE_VEHICLE].includes(type);
    const catalogue = factory || type === ItemType.ITEM_TYPE_BRAND;
    return {
      catalogue,
      brands: catalogue,
      categories: [ItemType.ITEM_TYPE_BRAND, ItemType.ITEM_TYPE_CATEGORY, ItemType.ITEM_TYPE_VEHICLE].includes(type),
      twins: type === ItemType.ITEM_TYPE_VEHICLE,
      factories: factory,
    };
  });
  protected readonly tab = computed(() => {
    const tabs = this.tabs();
    const brand = this.#brand();
    if ((this.#tab() === 'twins' || this.#tab() === 'catalogue') && brand !== null && !validID(brand)) return null;
    return (
      Object.entries(tabs).find(([key, visible]) => visible && key === this.#tab())?.[0] ??
      Object.entries(tabs).find(([, visible]) => visible)?.[0] ??
      null
    );
  });

  constructor() {
    effect(() => {
      if (isNotFoundError(this.resource.error()) || (this.item() && !this.tab())) this.#notFound.report();
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_ITEM_SELECT_PARENT,
    });
  }

  protected async select(itemID: string, parentId: string) {
    if (this.busy() || this.#id() !== itemID || itemID === parentId) return;
    this.busy.set(true);
    const url = this.#router.url;
    try {
      await firstValueFrom(this.#parentsApi.createItemParent(itemID, parentId));
      if (!this.#destroy.destroyed && this.#router.url === url && this.#id() === itemID) {
        void this.#router.navigate(['/moder/items/item', itemID], {queryParams: {tab: 'catalogue'}});
      }
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      this.busy.set(false);
    }
  }
}
