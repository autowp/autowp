import type {Item} from '@grpc/spec.pb';

import {
  ChangeDetectionStrategy,
  Component,
  computed,
  DestroyRef,
  effect,
  inject,
  signal,
  type WritableSignal,
} from '@angular/core';
import {takeUntilDestroyed} from '@angular/core/rxjs-interop';
import {RouterLink, RouterLinkActive, RouterOutlet} from '@angular/router';
import {ItemFields, ItemListOptions, ItemParentListOptions, ItemsRequest, ItemType} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {NgbDropdown, NgbDropdownMenu, NgbDropdownToggle} from '@ng-bootstrap/ng-bootstrap';
import {AuthService, Role} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {getItemTypeTranslation} from '@utils/translations';
import {isNotFoundError} from 'app/grpc';

import {ToastsService} from '../../toasts/toasts.service';
import {CategoriesService} from '../service';
export interface CategoryPathItem {
  children: WritableSignal<Item[] | undefined>;
  item: Item;
  loading: WritableSignal<boolean>;
  parentId: string;
  routerLink: string[];
}

@Component({
  selector: 'app-categories-category',
  imports: [
    ResourceStatus,
    RouterLink,
    NgbDropdown,
    NgbDropdownToggle,
    NgbDropdownMenu,
    RouterLinkActive,
    RouterOutlet,
  ],
  templateUrl: './categories-category.html',
  providers: [CategoriesService],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CategoriesCategory {
  protected readonly pageEnv = inject(PageEnvService);
  readonly #notFound = inject(NotFoundService);
  readonly #destroyRef = inject(DestroyRef);
  readonly #auth = inject(AuthService);
  readonly #categoriesService = inject(CategoriesService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  readonly #toastService = inject(ToastsService);

  protected readonly isModer = this.#auth.hasRole(Role.MODER);
  protected readonly canAddCar = this.#auth.hasRole(Role.CARS_MODER);

  protected readonly categoryDataResource = this.#categoriesService.resource;
  protected readonly categoryData = this.#categoriesService.data;

  protected readonly current = computed(() => this.categoryData()?.current);

  protected readonly category = computed(() => {
    const category = this.categoryData()?.category;
    if (!category) {
      return null;
    }

    return {
      queryParams: {item_type_id: category.itemTypeId, parent_id: category.id},
      title: getItemTypeTranslation(category.itemTypeId, 'add-sub-item'),
    };
  });

  protected readonly path = computed(() => {
    const pathItems = this.categoryData()?.pathItems;

    return pathItems?.map((pi): CategoryPathItem => ({
      children: signal<Item[] | undefined>(undefined),
      item: pi.item,
      loading: signal(false),
      parentId: pi.parentId,
      routerLink: pi.routerLink,
    }));
  });

  protected readonly ItemType = ItemType;

  constructor() {
    effect(() => {
      if (isNotFoundError(this.categoryDataResource.error())) {
        this.#notFound.report();
        return;
      }
      const current = this.categoryData()?.current;
      this.pageEnv.set({
        pageId: PageId.CATEGORIES,
        ...(current && {title: current.nameText}),
      });
    });
  }

  protected dropdownOpenChange(item: CategoryPathItem, open: boolean) {
    if (!open || item.loading() || item.children()) return;
    item.loading.set(true);
    this.#itemsClient
      .list(
        new ItemsRequest({
          fields: new ItemFields({
            nameHtml: true,
          }),
          language: this.#languageService.language,
          order: ItemsRequest.Order.NAME,
          options: new ItemListOptions({
            noParent: !item.parentId || item.parentId === '0',
            parent:
              item.parentId && item.parentId !== '0' ? new ItemParentListOptions({parentId: item.parentId}) : undefined,
            typeId: ItemType.ITEM_TYPE_CATEGORY,
          }),
        }),
      )
      .pipe(takeUntilDestroyed(this.#destroyRef))
      .subscribe({
        error: (error: unknown) => {
          item.loading.set(false);
          this.#toastService.handleError(error);
        },
        next: (response) => {
          item.children.set(response.items ?? []);
          item.loading.set(false);
        },
      });
  }
}
