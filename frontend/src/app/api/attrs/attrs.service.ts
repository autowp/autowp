import type {
  AttrAttribute,
  AttrAttributeType,
  AttrAttributeTypesResponse,
  AttrListOptionsResponse,
  AttrZone,
  AttrZonesResponse,
  ListAttributesResponse,
} from '@grpc/models';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {JsonApi} from '@services/json-api';
import {groupBy} from '@utils/group-by';
import {getAttrsTranslation} from '@utils/translations';
import {map, of, shareReplay, switchMap} from 'rxjs';

export interface AttrAttributeTreeItem extends AttrAttribute {
  childs: AttrAttributeTreeItem[];
}

function toTree(items: AttrAttribute[], parentID: string): AttrAttributeTreeItem[] {
  const children = groupBy(items, (item) => item.parentId);
  const build = (id: string): AttrAttributeTreeItem[] =>
    (children.get(id) ?? []).map((item) => ({...item, childs: build(item.id)}));
  return build(parentID);
}

@Service()
export class APIAttrsService {
  readonly #jsonApi = inject(JsonApi);

  public readonly attributesById$ = this.#jsonApi.get<ListAttributesResponse>('attrs/attributes').pipe(
    map((response) => new Map(response.items.map((attr) => [attr.id, attr]))),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  public readonly attributeTypes$: Observable<AttrAttributeType[]> = this.#jsonApi
    .getPublic<AttrAttributeTypesResponse>('attrs/attribute-types')
    .pipe(
      map((response) => response.items),
      shareReplay({bufferSize: 1, refCount: false}),
    );

  public readonly zones$: Observable<AttrZone[]> = this.#jsonApi.getPublic<AttrZonesResponse>('attrs/zones').pipe(
    map((response) => response.items),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  public getZone$(id: string): Observable<AttrZone | null> {
    return this.zones$.pipe(
      map((zones) => {
        for (const zone of zones) {
          if (zone.id === id) {
            return zone;
          }
        }
        return null;
      }),
    );
  }

  public getAttribute$(id: string): Observable<AttrAttribute | undefined> {
    return this.attributesById$.pipe(map((attrs) => attrs.get(id)));
  }

  public getAttributes$(zoneID: null | string, parentID: null | string): Observable<AttrAttributeTreeItem[]> {
    return this.#jsonApi
      .get<ListAttributesResponse>('attrs/attributes', {
        parentId: parentID ?? undefined,
        zoneId: zoneID ?? undefined,
      })
      .pipe(map((response) => toTree(response.items, parentID ?? '0')));
  }

  public getListOptions$(attributeId: string | undefined): Observable<AttrListOptionsResponse> {
    return this.#jsonApi.get<AttrListOptionsResponse>('attrs/list-options', {attributeId});
  }

  public getPath$(id: string): Observable<string[]> {
    return this.getAttribute$(id).pipe(
      switchMap((attr) => {
        if (!attr) {
          return of([]);
        }

        return this.getPath$(attr.parentId).pipe(
          map((parentPath) => parentPath.concat(getAttrsTranslation(attr.name))),
        );
      }),
    );
  }
}
