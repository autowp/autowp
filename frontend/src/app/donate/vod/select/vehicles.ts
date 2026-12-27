import type {ItemParentsApi} from '@services/item-parents-api';

import {
  ItemFields,
  ItemListOptions,
  ItemParentFields,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemType,
} from '@grpc/spec.pb';
import {map} from 'rxjs';

export function loadVehicles(client: ItemParentsApi, language: string, parentId: string, parentType: ItemType) {
  return client
    .getItemParents(
      new ItemParentsRequest({
        language,
        fields: new ItemParentFields({
          item: new ItemFields({childsCount: true, isCompilesItemOfDay: true, nameHtml: true}),
        }),
        options: new ItemParentListOptions({
          parentId,
          parent: new ItemListOptions({typeId: parentType}),
          item: new ItemListOptions({typeId: ItemType.ITEM_TYPE_VEHICLE}),
        }),
        order: ItemParentsRequest.Order.AUTO,
      }),
    )
    .pipe(map((response) => response.items ?? []));
}
