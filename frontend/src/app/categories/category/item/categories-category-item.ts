import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {
  ItemParentFields,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemType,
  PictureFields,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/models';
import {AuthService} from '@services/auth-service';
import {ItemParentsApi} from '@services/item-parents-api';
import {LanguageService} from '@services/language';
import {PicturesApi} from '@services/pictures-api';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {RemarkModule} from 'ngx-remark';
import {map} from 'rxjs';

import {Paginator} from '../../../paginator/paginator/paginator';
import {CategoriesListItem} from '../../categories-list-item';
import {CategoriesService, categoryItemFields} from '../../service';

@Component({
  selector: 'app-categories-category-item',
  imports: [ResourceStatus, CategoriesListItem, RouterLink, Paginator, RemarkModule],
  templateUrl: './categories-category-item.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CategoriesCategoryItem {
  readonly #auth = inject(AuthService);
  readonly #categoriesService = inject(CategoriesService);
  readonly #picturesApi = inject(PicturesApi);
  readonly #languageService = inject(LanguageService);
  readonly #parentsApi = inject(ItemParentsApi);

  // The edit permission depends on authentication, including after anonymous SSR.
  readonly #authenticated = this.#auth.authenticated;

  protected readonly categoryData = this.#categoriesService.data;

  protected readonly current = computed(() => this.categoryData()?.current);

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  protected readonly itemParentsResource = rxResource({
    id: `categories-category-item-parents-${this.#categoriesService.key}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      if (this.#authenticated() === undefined) return undefined;
      const data = this.categoryData();

      return data?.current?.childsCount
        ? {
            authenticated: this.#authenticated(),
            category: data.category,
            current: data.current,
            page: this.page(),
            pathCatnames: data.pathCatnames,
          }
        : undefined;
    },
    stream: ({params: {category, current, page, pathCatnames}}) =>
      this.#parentsApi
        .getItemParents(
          ItemParentsRequest.create({
            fields: ItemParentFields.create({
              item: categoryItemFields(),
            }),
            language: this.#languageService.language,
            limit: 10,
            options: ItemParentListOptions.create({
              parentId: current.id,
            }),
            order: ItemParentsRequest.Order.CATEGORIES_FIRST,
            page,
          }),
        )
        .pipe(
          map((response) => ({
            items: response.items.map((itemParent) => ({
              item: itemParent,
              parentRouterLink: [
                '/category',
                ...(itemParent.item?.itemTypeId === ItemType.ITEM_TYPE_CATEGORY
                  ? [itemParent.item.catname]
                  : // eslint-disable-next-line sonarjs/no-nested-conditional -- Prefer a direct category over a nested path or fallback.
                    category
                    ? [category.catname, ...pathCatnames, itemParent.catname]
                    : []),
              ],
            })),
            paginator: response.paginator,
          })),
        ),
  });

  protected readonly itemParentsData = computed(() =>
    this.itemParentsResource.hasValue() ? this.itemParentsResource.value() : undefined,
  );

  protected readonly picturesResource = rxResource({
    id: `categories-category-item-pictures-${this.#categoriesService.key}`,
    params: () => {
      const data = this.categoryData();

      return data?.category && data.current?.childsCount && data.current.itemTypeId !== ItemType.ITEM_TYPE_CATEGORY
        ? {
            category: data.category,
            current: data.current,
            pathCatnames: data.pathCatnames,
          }
        : undefined;
    },
    stream: ({params: {category, current, pathCatnames}}) => {
      return this.#picturesApi
        .getPictures(
          PicturesRequest.create({
            fields: PictureFields.create({nameText: true, thumbMedium: true}),
            language: this.#languageService.language,
            limit: 4,
            options: PictureListOptions.create({
              pictureItem: PictureItemListOptions.create({
                itemId: current.id,
                typeId: PictureItemType.PICTURE_ITEM_CONTENT,
              }),
              status: PictureStatus.PICTURE_STATUS_ACCEPTED,
            }),
          }),
        )
        .pipe(
          map((response) =>
            response.items.map((picture) => ({
              picture,
              route: ['/category', category.catname, ...pathCatnames, 'pictures', picture.identity],
            })),
          ),
        );
    },
  });

  protected readonly currentRouterLinkPrefix = computed(() => {
    const data = this.categoryData();
    if (!data?.category || !data.current) {
      return null;
    }

    if (data.current.itemTypeId === ItemType.ITEM_TYPE_CATEGORY) {
      return ['/category', data.current.catname];
    }

    return ['/category', data.category.catname, ...data.pathCatnames];
  });

  protected readonly itemData = computed(() => {
    const current = this.current();
    return current && current.itemTypeId !== ItemType.ITEM_TYPE_CATEGORY && !current.childsCount ? current : undefined;
  });
}
