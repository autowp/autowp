import {ItemType} from '@grpc/models';

const photoItemTypes = new Set<ItemType>([
  ItemType.ITEM_TYPE_BRAND,
  ItemType.ITEM_TYPE_ENGINE,
  ItemType.ITEM_TYPE_FACTORY,
  ItemType.ITEM_TYPE_MUSEUM,
  ItemType.ITEM_TYPE_VEHICLE,
]);

export function canHavePhoto(type: ItemType): boolean {
  return photoItemTypes.has(type);
}
