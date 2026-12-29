import type {Item} from '@grpc/models';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, ChangeDetectorRef, Component, computed, inject, input, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {
  ItemParentCacheListOptions,
  ItemType,
  PictureFields,
  PictureItemListOptions,
  PictureListOptions,
  PicturesRequest,
} from '@grpc/models';
import {AuthService, Role} from '@services/auth-service';
import {CatalogueDetailsApi} from '@services/catalogue-details-api';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PicturesApi} from '@services/pictures-api';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {validID} from '@utils/route-param';
import {getItemTypeTranslation} from '@utils/translations';
import {isNotFoundError, notFoundError} from 'app/api-error';
import {ToastsService} from 'app/toasts/toasts.service';
import {catchError, defer, firstValueFrom, of, tap, throwError} from 'rxjs';

import {ModerItemsItemCatalogue} from './catalogue/moder-items-item-catalogue';
import {ModerItemsItemGdpr} from './gdpr/moder-items-item-gdpr';
import {ModerItemsItemLinks} from './links/moder-items-item-links';
import {ModerItemsItemLogo} from './logo/moder-items-item-logo';
import {ModerItemsItemMeta} from './meta/moder-items-item-meta';
import {ModerItemsItemName} from './name/moder-items-item-name';
import {ModerItemsItemPictures} from './pictures/moder-items-item-pictures';
import {ModerItemsItemTree} from './tree/moder-items-item-tree';
import {ModerItemsItemVehicles} from './vehicles/moder-items-item-vehicles';
interface Tab {
  count: number;
  visible: boolean;
}

@Component({
  selector: 'app-moder-items-item',
  imports: [
    ResourceStatus,
    RouterLink,
    ModerItemsItemMeta,
    ModerItemsItemName,
    ModerItemsItemLogo,
    ModerItemsItemCatalogue,
    ModerItemsItemVehicles,
    ModerItemsItemTree,
    ModerItemsItemPictures,
    ModerItemsItemLinks,
    ModerItemsItemGdpr,
  ],
  templateUrl: './moder-items-item.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItem {
  readonly #auth = inject(AuthService);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #toastService = inject(ToastsService);
  readonly #details = inject(CatalogueDetailsApi);
  readonly #itemsApi = inject(ItemsApi);
  readonly #picturesApi = inject(PicturesApi);
  readonly #languageService = inject(LanguageService);
  readonly #cdr = inject(ChangeDetectorRef);

  protected readonly canManageCatalogue = this.#auth.hasRole(Role.CARS_MODER);
  protected readonly subscribing = signal(false);
  protected readonly specsAllowed = signal(false);
  protected readonly canEditSpecifications = this.#auth.authenticated;

  protected readonly metaTab: Tab = {
    count: 0,
    visible: true,
  };
  protected readonly nameTab: Tab = {
    count: 0,
    visible: true,
  };
  protected readonly logoTab: Tab = {
    count: 0,
    visible: true,
  };
  protected readonly catalogueTab: Tab = {
    count: 0,
    visible: true,
  };
  protected readonly vehiclesTab: Tab = {
    count: 0,
    visible: true,
  };
  protected readonly treeTab: Tab = {
    count: 0,
    visible: true,
  };
  protected readonly picturesTab: Tab = {
    count: 0,
    visible: true,
  };
  protected readonly linksTab: Tab = {
    count: 0,
    visible: true,
  };
  protected readonly gdprTab: Tab = {
    count: 0,
    visible: true,
  };

  readonly tab = input('meta', {
    // eslint-disable-next-line @typescript-eslint/prefer-nullish-coalescing -- Empty ?tab= also selects the default tab.
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) || 'meta',
  });

  readonly id = input('', {
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? '',
  });

  protected readonly itemResource = rxResource({
    params: () => this.id(),
    stream: ({params: id}) =>
      defer(() =>
        !validID(id)
          ? notFoundError()
          : this.#itemsApi.item({
              fields: {
                childsCount: true,
                engineVehiclesCount: true,
                exactPicturesCount: true,
                fullName: true,
                itemLanguageCount: true,
                linksCount: true,
                location: true,
                logo: true,
                meta: true,
                nameDefault: true,
                nameHtml: true,
                nameText: true,
                parentsCount: true,
                specificationsCount: true,
                subscription: true,
              },
              id,
              language: this.#languageService.language,
            }),
      ).pipe(
        catchError((err: unknown) => {
          if (isNotFoundError(err)) this.#notFound.report();
          else this.#toastService.handleError(err);
          return throwError(() => err);
        }),
        tap((item) => {
          this.#pageEnv.set({
            layout: {isAdminPage: true},
            pageId: PageId.MODER_ITEM,
            title: item.nameText,
          });

          const typeID = item.itemTypeId;

          this.specsAllowed.set(
            ([ItemType.ITEM_TYPE_ENGINE, ItemType.ITEM_TYPE_VEHICLE] as ItemType[]).includes(typeID),
          );

          this.nameTab.count = item.itemLanguageCount;
          this.logoTab.count = item.logo ? 1 : 0;
          this.catalogueTab.count = item.parentsCount + item.childsCount;
          this.vehiclesTab.count = item.engineVehiclesCount;
          this.picturesTab.count = item.exactPicturesCount;
          this.linksTab.count = item.linksCount;

          this.metaTab.visible = true;
          this.nameTab.visible = true;
          this.catalogueTab.visible = !(
            [ItemType.ITEM_TYPE_COPYRIGHT, ItemType.ITEM_TYPE_MUSEUM] as ItemType[]
          ).includes(typeID);
          this.treeTab.visible = !([ItemType.ITEM_TYPE_COPYRIGHT, ItemType.ITEM_TYPE_MUSEUM] as ItemType[]).includes(
            typeID,
          );
          this.linksTab.visible = (
            [ItemType.ITEM_TYPE_BRAND, ItemType.ITEM_TYPE_MUSEUM, ItemType.ITEM_TYPE_PERSON] as ItemType[]
          ).includes(typeID);
          this.logoTab.visible = typeID === ItemType.ITEM_TYPE_BRAND;
          this.gdprTab.visible = typeID === ItemType.ITEM_TYPE_PERSON;
          this.vehiclesTab.visible = typeID === ItemType.ITEM_TYPE_ENGINE;
          this.picturesTab.visible = (
            [
              ItemType.ITEM_TYPE_BRAND,
              ItemType.ITEM_TYPE_COPYRIGHT,
              ItemType.ITEM_TYPE_ENGINE,
              ItemType.ITEM_TYPE_FACTORY,
              ItemType.ITEM_TYPE_MUSEUM,
              ItemType.ITEM_TYPE_PERSON,
              ItemType.ITEM_TYPE_VEHICLE,
            ] as ItemType[]
          ).includes(typeID);
          this.#cdr.markForCheck();
        }),
      ),
  });
  protected readonly item = computed(() => (this.itemResource.hasValue() ? this.itemResource.value() : undefined));

  protected readonly showCatalogue = computed(
    () => !!this.item() && this.canManageCatalogue() && this.catalogueTab.visible,
  );
  protected readonly activeTab = computed(() => {
    this.item();
    const tabs: Record<string, Tab> = {
      meta: this.metaTab,
      name: this.nameTab,
      logo: this.logoTab,
      catalogue: {...this.catalogueTab, visible: !!this.showCatalogue()},
      vehicles: this.vehiclesTab,
      tree: this.treeTab,
      pictures: this.picturesTab,
      links: this.linksTab,
      gdpr: this.gdprTab,
    };
    return tabs[this.tab()]?.visible ? this.tab() : 'meta';
  });

  protected readonly treeResource = rxResource({
    params: () => {
      const item = this.item();
      return this.tab() === 'tree' && this.treeTab.visible ? (item ?? null) : null;
    },
    stream: ({params}) =>
      params === null
        ? of(undefined)
        : defer(() => {
            const item = params;
            return defer(() => this.#details.tree(item.id, this.#languageService.language));
          }),
  });
  protected readonly tree = computed(() => (this.treeResource.hasValue() ? this.treeResource.value() : undefined));

  protected readonly randomPictureResource = rxResource({
    params: () => this.item()?.id,
    stream: ({params: id}) =>
      this.#picturesApi
        .getPicture(
          PicturesRequest.create({
            fields: PictureFields.create({thumbMedium: true}),
            limit: 1,
            options: PictureListOptions.create({
              pictureItem: PictureItemListOptions.create({
                itemParentCacheAncestor: ItemParentCacheListOptions.create({parentId: id}),
              }),
            }),
            order: PicturesRequest.Order.ORDER_CREATED_AT_DESC,
          }),
        )
        .pipe(catchError((error: unknown) => (isNotFoundError(error) ? of(undefined) : throwError(() => error)))),
  });
  protected readonly randomPicture = computed(() =>
    this.randomPictureResource.hasValue() ? this.randomPictureResource.value() : undefined,
  );

  protected async toggleSubscription(item: Item) {
    if (!this.canManageCatalogue() || this.subscribing()) return;
    this.subscribing.set(true);
    const subscribed = !item.subscription;
    try {
      await firstValueFrom(this.#details.subscribe(item.id, subscribed));
      const current = this.item();
      if (current?.id === item.id) {
        current.subscription = subscribed;
        this.#cdr.markForCheck();
      }
    } catch (error: unknown) {
      this.#toastService.handleError(error);
    } finally {
      this.subscribing.set(false);
    }
  }

  protected getItemTypeTranslation(id: ItemType, type: string) {
    return getItemTypeTranslation(id, type);
  }
}
