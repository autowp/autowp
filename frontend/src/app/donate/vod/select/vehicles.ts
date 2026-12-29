import type {ItemParentsApi} from '@services/item-parents-api';

import {
  ItemFields,
  ItemListOptions,
  ItemParentFields,
  ItemParentListOptions,
  ItemParentsRequest,
  ItemType,
} from '@grpc/models';
import {map} from 'rxjs';

export function loadVehicles(client: ItemParentsApi, language: string, parentId: string, parentType: ItemType) {
  return client
    .getItemParents(
      ItemParentsRequest.create({
        language,
        fields: ItemParentFields.create({
          item: ItemFields.create({childsCount: true, isCompilesItemOfDay: true, nameHtml: true}),
        }),
        options: ItemParentListOptions.create({
          parentId,
          parent: ItemListOptions.create({typeId: parentType}),
          item: ItemListOptions.create({typeId: ItemType.ITEM_TYPE_VEHICLE}),
        }),
        order: ItemParentsRequest.Order.AUTO,
      }),
    )
    .pipe(map((response) => response.items));
}
