import type {ActivatedRoute} from '@angular/router';
import type {ChildsCount, Item, ItemParent, PathTreeItemParent, Picture} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {GetCataloguePathRequest, ItemFields, ItemParentType, ItemType} from '@grpc/spec.pb';
import {type APIItemChildsCounts} from '@services/item';
import {ItemParentsApi} from '@services/item-parents-api';
import {LanguageService} from '@services/language';
import {perspectiveIDLogotype, perspectiveIDMixed} from '@services/picture';
import {notFoundError} from 'app/api-error';
import {distinctUntilChanged, map, of, switchMap} from 'rxjs';

export interface Breadcrumbs {
  html: string;
  routerLink: string[];
}

export interface CatalogueData {
  brand: Item;
  path: ItemParent[];
  type: string;
}

@Service()
export class CatalogueService {
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #languageService = inject(LanguageService);

  public static pathToBreadcrumbs(brand: Item, path: ItemParent[]): Breadcrumbs[] {
    const result: Breadcrumbs[] = [];
    const routerLink = ['/', brand.catname];
    for (const item of path) {
      routerLink.push(item.catname);
      result.push({
        html: item.item?.nameHtml ?? '',
        routerLink: [...routerLink],
      });
    }
    return result;
  }

  public resolveCatalogue$(
    route: ActivatedRoute,
    fields = new ItemFields(),
    isModer = false,
    leafFields?: ItemFields,
  ): Observable<CatalogueData> {
    return route.paramMap.pipe(
      map((params) => ({
        brand: params.get('brand') ?? '',
        path: params.get('path') ?? '',
        type: params.get('type') ?? 'default',
      })),
      // Changing only the selected photograph does not change the catalogue path.
      distinctUntilChanged((a, b) => a.brand === b.brand && a.path === b.path && a.type === b.type),
      switchMap(({brand, path, type}) => {
        if (!brand || !path) return notFoundError();
        return this.#parentsApi
          .getCataloguePath(
            new GetCataloguePathRequest({
              brand,
              path,
              language: this.#languageService.language,
              fields: new ItemFields({
                ...fields.toObject(),
                nameHtml: true,
                nameText: true,
                inboxPicturesCount: isModer,
                commentsAttentionsCount: isModer,
              }),
              leafFields,
            }),
          )
          .pipe(
            switchMap((response) =>
              response.brand && response.path?.at(-1)?.item
                ? of({brand: response.brand, path: response.path, type})
                : notFoundError(),
            ),
          );
      }),
    );
  }

  private pictureRouterLinkItem(parent: PathTreeItemParent): null | string[] {
    switch (parent.item?.itemTypeId) {
      case ItemType.ITEM_TYPE_BRAND:
        return ['/', parent.item.catname, parent.catname];
      case ItemType.ITEM_TYPE_ENGINE:
      case ItemType.ITEM_TYPE_VEHICLE:
        for (const sparent of parent.item.parents ?? []) {
          const path = this.pictureRouterLinkItem(sparent);
          if (path) {
            return path.concat([parent.catname]);
          }
        }
        break;
    }
    return null;
  }

  public picturePathToRoute(picture: Picture): string[] {
    for (const pictureItem of picture.path ?? []) {
      switch (pictureItem.item?.itemTypeId) {
        case ItemType.ITEM_TYPE_BRAND:
          switch (pictureItem.perspectiveId) {
            case perspectiveIDLogotype: // logo
              return ['/', pictureItem.item.catname, 'logotypes', picture.identity];
            case perspectiveIDMixed: // mixed
              return ['/', pictureItem.item.catname, 'mixed', picture.identity];
            default:
              return ['/', pictureItem.item.catname, 'other', picture.identity];
          }
        case ItemType.ITEM_TYPE_ENGINE:
        case ItemType.ITEM_TYPE_VEHICLE:
          for (const parent of pictureItem.item.parents ?? []) {
            const path = this.pictureRouterLinkItem(parent);
            if (path) {
              return path.concat(['pictures', picture.identity]);
            }
          }
          break;
      }
    }

    return ['/picture', picture.identity];
  }
}

export const convertChildsCounts = (value: ChildsCount[]): APIItemChildsCounts => {
  const result = {
    sport: 0,
    stock: 0,
    tuning: 0,
  };
  value.forEach((v) => {
    switch (v.type) {
      case ItemParentType.ITEM_TYPE_DEFAULT:
        result.stock = v.count;
        break;
      case ItemParentType.ITEM_TYPE_SPORT:
        result.sport = v.count;
        break;
      case ItemParentType.ITEM_TYPE_TUNING:
        result.tuning = v.count;
        break;
    }
  });

  return result;
};
