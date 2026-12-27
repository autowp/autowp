import type {
  ChildsCount,
  DfDistance,
  DfDistances,
  GalleryResponse,
  Item,
  ItemOfDayPicture,
  ItemParent,
  ItemParentCache,
  ItemParentCaches,
  ItemParents,
  Newbox,
  NewboxGroup,
  PathTreeItem,
  PathTreeItemParent,
  Picture,
  PictureItem,
  PictureItems,
  PictureSiblings,
  PicturesList,
  PicturesPages,
  PreviewPictures,
} from '@grpc/spec.pb';

import {ItemParentType, ItemType, PictureItemType, PictureLicense, PictureStatus} from '@grpc/spec.pb';

// The gallery and catalogue share view models with the Items gRPC client.
function timestamp(value: string) {
  const fraction = /\.(\d+)/.exec(value)?.[1] ?? '';
  return {seconds: String(Math.floor(Date.parse(value) / 1000)), nanos: Number(fraction.padEnd(9, '0'))};
}

function childsCount(value: ChildsCount.AsProtobufJSON): ChildsCount.AsObject {
  return {
    ...value,
    type: ItemParentType[value.type as keyof typeof ItemParentType],
  };
}

function dfDistance(value: DfDistance.AsProtobufJSON): DfDistance.AsObject {
  return {
    ...value,
    dstPicture: value.dstPicture ? picture(value.dstPicture) : undefined,
  };
}

function dfDistances(value: DfDistances.AsProtobufJSON): DfDistances.AsObject {
  return {
    ...value,
    items: (value.items ?? []).map(dfDistance),
  };
}

export function galleryResponse(value: GalleryResponse.AsProtobufJSON): GalleryResponse.AsObject {
  return {
    ...value,
    items: (value.items ?? []).map(picture),
    status: PictureStatus[value.status as keyof typeof PictureStatus],
  };
}

export function item(value: Item.AsProtobufJSON): Item.AsObject {
  return {
    ...value,
    itemTypeId: ItemType[value.itemTypeId as keyof typeof ItemType],
    logo: value.logo ?? undefined,
    logo120: value.logo120 ?? undefined,
    brandicon: value.brandicon ?? undefined,
    location: value.location ?? undefined,
    produced: value.produced == null ? undefined : {value: value.produced},
    design: value.design ?? undefined,
    childsCounts: (value.childsCounts ?? []).map(childsCount),
    publicRoutes: value.publicRoutes ?? [],
    pictureItems: value.pictureItems ? pictureItems(value.pictureItems) : undefined,
    altNames: value.altNames ?? [],
    links: value.links ? {items: value.links.items ?? []} : undefined,
    categories: (value.categories ?? []).map(item),
    twins: (value.twins ?? []).map(item),
    itemParentChilds: value.itemParentChilds ? itemParents(value.itemParentChilds) : undefined,
    previewPictures: value.previewPictures ? previewPictures(value.previewPictures) : undefined,
    engineVehicles: (value.engineVehicles ?? []).map(item),
    relatedGroupPictures: value.relatedGroupPictures ?? [],
    itemOfDayPictures: (value.itemOfDayPictures ?? []).map(itemOfDayPicture),
    today: value.today == null ? undefined : {value: value.today},
    specsContributors: value.specsContributors ?? [],
    categoryPreview: value.categoryPreview ?? undefined,
  };
}

function itemOfDayPicture(value: ItemOfDayPicture.AsProtobufJSON): ItemOfDayPicture.AsObject {
  return {
    ...value,
    thumb: value.thumb ?? undefined,
  };
}

export function itemParent(value: ItemParent.AsProtobufJSON): ItemParent.AsObject {
  return {
    ...value,
    type: ItemParentType[value.type as keyof typeof ItemParentType],
    item: value.item ? item(value.item) : undefined,
    parent: value.parent ? item(value.parent) : undefined,
    duplicateParent: value.duplicateParent ? item(value.duplicateParent) : undefined,
    duplicateChild: value.duplicateChild ? item(value.duplicateChild) : undefined,
    childDescendantPictures: value.childDescendantPictures ? picturesList(value.childDescendantPictures) : undefined,
    translations: value.translations ?? [],
  };
}

function itemParentCache(value: ItemParentCache.AsProtobufJSON): ItemParentCache.AsObject {
  return {
    ...value,
    parentItem: value.parentItem ? item(value.parentItem) : undefined,
  };
}

function itemParentCaches(value: ItemParentCaches.AsProtobufJSON): ItemParentCaches.AsObject {
  return {
    ...value,
    items: (value.items ?? []).map(itemParentCache),
  };
}

export function itemParents(value: ItemParents.AsProtobufJSON): ItemParents.AsObject {
  return {
    ...value,
    items: (value.items ?? []).map(itemParent),
    paginator: value.paginator ?? undefined,
  };
}

export function newbox(value: Newbox.AsProtobufJSON): Newbox.AsObject {
  return {
    ...value,
    groups: (value.groups ?? []).map(newboxGroup),
    prevDate: value.prevDate ?? undefined,
    currentDate: value.currentDate ?? undefined,
    nextDate: value.nextDate ?? undefined,
    paginator: value.paginator ?? undefined,
  };
}

function newboxGroup(value: NewboxGroup.AsProtobufJSON): NewboxGroup.AsObject {
  return {
    ...value,
    item: value.item ? item(value.item) : undefined,
    pictures: (value.pictures ?? []).map(picture),
  };
}

function pathTreeItem(value: PathTreeItem.AsProtobufJSON): PathTreeItem.AsObject {
  return {
    ...value,
    itemTypeId: ItemType[value.itemTypeId as keyof typeof ItemType],
    parents: (value.parents ?? []).map(pathTreeItemParent),
  };
}

function pathTreeItemParent(value: PathTreeItemParent.AsProtobufJSON): PathTreeItemParent.AsObject {
  return {
    ...value,
    item: value.item ? pathTreeItem(value.item) : undefined,
  };
}

export function picture(value: Picture.AsProtobufJSON): Picture.AsObject {
  return {
    ...value,
    image: value.image ?? undefined,
    point: value.point ?? undefined,
    thumbMedium: value.thumbMedium ?? undefined,
    thumbLarge: value.thumbLarge ?? undefined,
    status: PictureStatus[value.status as keyof typeof PictureStatus],
    votes: value.votes ?? undefined,
    path: (value.path ?? []).map((link) => ({...link, item: link.item ? pathTreeItem(link.item) : undefined})),
    pictureItems: value.pictureItems ? pictureItems(value.pictureItems) : undefined,
    imageGallery: value.imageGallery ?? undefined,
    imageGalleryFull: value.imageGalleryFull ?? undefined,
    dfDistances: value.dfDistances ? dfDistances(value.dfDistances) : undefined,
    createTime: value.createTime ? timestamp(value.createTime) : undefined,
    pictureModerVotes: value.pictureModerVotes ? {items: value.pictureModerVotes.items ?? []} : undefined,
    replaceable: value.replaceable ? picture(value.replaceable) : undefined,
    rights: value.rights ?? undefined,
    siblings: value.siblings ? pictureSiblings(value.siblings) : undefined,
    takenDate: value.takenDate ?? undefined,
    previewLarge: value.previewLarge ?? undefined,
    paginator: value.paginator ? picturesPages(value.paginator) : undefined,
    crop: value.crop ?? undefined,
    authorSuggestions: (value.authorSuggestions ?? []).map((entry) => ({
      ...entry,
      item: entry.item ? item(entry.item) : undefined,
    })),
    license: PictureLicense[value.license as keyof typeof PictureLicense],
    changeSourceUrlDate: value.changeSourceUrlDate ? timestamp(value.changeSourceUrlDate) : undefined,
  };
}

export function pictureItem(value: PictureItem.AsProtobufJSON): PictureItem.AsObject {
  return {
    ...value,
    type: PictureItemType[value.type as keyof typeof PictureItemType],
    crop: value.crop ?? undefined,
    item: value.item ? item(value.item) : undefined,
    itemParentCacheAncestors: value.itemParentCacheAncestors
      ? itemParentCaches(value.itemParentCacheAncestors)
      : undefined,
    picture: value.picture ? picture(value.picture) : undefined,
    createTime: value.createTime ? timestamp(value.createTime) : undefined,
  };
}

export function pictureItems(value: PictureItems.AsProtobufJSON): PictureItems.AsObject {
  return {
    ...value,
    items: (value.items ?? []).map(pictureItem),
  };
}

function pictureSiblings(value: PictureSiblings.AsProtobufJSON): PictureSiblings.AsObject {
  return {
    ...value,
    prev: value.prev ? picture(value.prev) : undefined,
    next: value.next ? picture(value.next) : undefined,
    prevNew: value.prevNew ? picture(value.prevNew) : undefined,
    nextNew: value.nextNew ? picture(value.nextNew) : undefined,
  };
}

export function picturesList(value: PicturesList.AsProtobufJSON): PicturesList.AsObject {
  return {
    ...value,
    items: (value.items ?? []).map(picture),
    paginator: value.paginator ?? undefined,
  };
}

function picturesPages(value: PicturesPages.AsProtobufJSON): PicturesPages.AsObject {
  return {
    ...value,
    pagesInRange: value.pagesInRange ?? [],
  };
}

function previewPictures(value: PreviewPictures.AsProtobufJSON): PreviewPictures.AsObject {
  return {
    ...value,
    pictures: (value.pictures ?? []).map((slot) => ({
      null: 0,
      picture: slot.picture ? picture(slot.picture) : undefined,
    })),
  };
}
