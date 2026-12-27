import type {AttrAttributeTypesResponse, AttrZonesResponse, ListAttributesResponse} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {inject, Service} from '@angular/core';
import {AttrAttribute, AttrAttributeType, AttrListOptionsResponse, AttrZone} from '@grpc/spec.pb';
import {JsonApi} from '@services/json-api';
import {groupBy} from '@utils/group-by';
import {getAttrsTranslation} from '@utils/translations';
import {map, of, shareReplay, switchMap} from 'rxjs';

export interface AttrAttributeTreeItem extends AttrAttribute.AsObject {
  childs: AttrAttributeTreeItem[];
}

function attribute(value: AttrAttribute.AsProtobufJSON): AttrAttribute {
  return new AttrAttribute({...value, typeId: AttrAttributeType.Id[value.typeId as keyof typeof AttrAttributeType.Id]});
}

function toTree(items: AttrAttribute[], parentID: string): AttrAttributeTreeItem[] {
  const children = groupBy(items, (item) => item.parentId);
  const build = (id: string): AttrAttributeTreeItem[] =>
    (children.get(id) ?? []).map((item) => ({...item.toObject(), childs: build(item.id)}));
  return build(parentID);
}

@Service()
export class APIAttrsService {
  readonly #jsonApi = inject(JsonApi);

  public readonly attributesById$ = this.#jsonApi.get<ListAttributesResponse.AsProtobufJSON>('attrs/attributes').pipe(
    map((response) => new Map(response.items?.map((attr) => [attr.id, attribute(attr)]))),
    shareReplay({bufferSize: 1, refCount: false}),
  );

  public readonly attributeTypes$: Observable<AttrAttributeType[]> = this.#jsonApi
    .getPublic<AttrAttributeTypesResponse.AsProtobufJSON>('attrs/attribute-types')
    .pipe(
      map((response) =>
        (response.items ?? []).map(
          (value) =>
            new AttrAttributeType({...value, id: AttrAttributeType.Id[value.id as keyof typeof AttrAttributeType.Id]}),
        ),
      ),
      shareReplay({bufferSize: 1, refCount: false}),
    );

  public readonly zones$: Observable<AttrZone[]> = this.#jsonApi
    .getPublic<AttrZonesResponse.AsProtobufJSON>('attrs/zones')
    .pipe(
      map((response) => (response.items ?? []).map((value) => new AttrZone(value))),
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
      .get<ListAttributesResponse.AsProtobufJSON>('attrs/attributes', {
        parentId: parentID ?? undefined,
        zoneId: zoneID ?? undefined,
      })
      .pipe(map((response) => toTree((response.items ?? []).map(attribute), parentID ?? '0')));
  }

  public getListOptions$(attributeId: string | undefined): Observable<AttrListOptionsResponse> {
    return this.#jsonApi
      .get<AttrListOptionsResponse.AsProtobufJSON>('attrs/list-options', {attributeId})
      .pipe(map((value) => new AttrListOptionsResponse({items: value.items ?? []})));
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
