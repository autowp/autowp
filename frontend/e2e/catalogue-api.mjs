const brand = {nameHtml: 'Lancia', id: '41', catname: 'lancia', nameText: 'Lancia', nameOnly: 'Lancia'};
const delta = {id: '42', nameHtml: 'Lancia Delta', route: ['/lancia', 'delta']};
const saab = {id: '43', nameHtml: 'Saab 600', route: ['/saab', '600']};
const picture = {
  id: '9007199254740997',
  identity: 'tx7abc',
  nameHtml: 'Lancia Delta at Turin',
  nameText: 'Lancia Delta at Turin',
  status: 'PICTURE_STATUS_ACCEPTED',
  license: 'PICTURE_LICENSE_ALL_RIGHTS_RESERVED',
  sourceUrl: '',
  ownerId: '0',
  width: 1600,
  height: 900,
  previewLarge: {src: '/favicons/favicon-32x32.png', width: 32, height: 32},
};
const emptyList = {items: [], paginator: null};

function searchItems(request) {
  const {options, fields, language} = request ?? {};
  if (language !== 'en' || !options) return;
  if (options.typeId === 'ITEM_TYPE_BRAND' && options.catname === brand.catname) {
    return {items: [brand], paginator: null};
  }
  if (options.typeId === 'ITEM_TYPE_CATEGORY' && options.noParent && fields?.descendantsCount) {
    return {
      items: [{id: '51', catname: 'hatchbacks', nameHtml: 'European hatchbacks', descendantsCount: 2}],
      paginator: null,
    };
  }
  if (options.typeId === 'ITEM_TYPE_TWINS' && fields?.itemParentChilds) {
    return {
      items: [
        {
          id: '52',
          nameHtml: 'Delta and 600',
          itemParentChilds: {items: [delta, saab].map((item) => ({itemId: item.id, item}))},
          hasChildSpecs: true,
        },
      ],
      paginator: null,
    };
  }
  if (options.ancestor?.parentId === brand.id && options.dateful) {
    const cars = [
      {
        ...delta,
        childsCounts: [],
        hasSpecs: true,
        itemTypeId: 'ITEM_TYPE_VEHICLE',
        twins: [{id: '52'}],
        categories: [{id: '51', catname: 'hatchbacks', nameHtml: 'European hatchbacks'}],
      },
    ];
    return {items: !options.itemVehicleType || options.itemVehicleType.vehicleTypeId === '1' ? cars : []};
  }
  if (options.typeId === 'ITEM_TYPE_BRAND' && options.descendant?.pictureItemsByItemId?.pictures?.ownerId === '84') {
    return {items: [brand]};
  }
  if (options.descendant || options.child) return emptyList;
}

export function catalogueResponse(method, url, body) {
  switch (method + ' ' + url.pathname) {
    case 'GET /api/v3/brands/top':
      return {total: 1, brands: [{id: '41', catname: 'lancia', name: 'Lancia', itemsCount: 19, newItemsCount: 2}]};
    case 'GET /api/v3/categories/top':
      return {items: [{id: '51', catname: 'hatchbacks', name: 'European hatchbacks', count: 15, newCount: 2}]};
    case 'GET /api/v3/factories/top':
      return {items: [{id: '681', name: 'Equatorial works', count: 25, newCount: 3}]};
    case 'GET /api/v3/items/specs':
      return {
        items: [
          {
            id: '4',
            name: 'European specification',
            shortName: 'EU',
            childs: [{id: '5', name: 'Italian specification', shortName: 'IT', childs: []}],
          },
        ],
      };
    case 'GET /api/v3/items/683':
      return {
        id: '683',
        nameHtml: 'Lancia Delta',
        isCompilesItemOfDay: true,
        route: ['/lancia', 'delta'],
        itemOfDayPictures: [],
      };
    case 'GET /api/v3/items/680':
    case 'GET /api/v3/items/681': {
      const factory = url.pathname.endsWith('/681');
      const name = factory ? 'Equatorial works' : 'Meridian museum';
      return {
        id: factory ? '681' : '680',
        itemTypeId: factory ? 'ITEM_TYPE_FACTORY' : 'ITEM_TYPE_MUSEUM',
        nameHtml: name,
        nameText: name,
        location: factory ? {latitude: 0, longitude: 31} : {latitude: 51, longitude: 0},
        description: 'Visit the collection',
      };
    }
    case 'GET /api/v3/brands':
      if (url.searchParams.get('language') === 'en') {
        return {
          lines: [
            {
              category: 'LATIN',
              characters: [
                {
                  id: 'A',
                  character: 'A',
                  items: ['Abarth', 'Acura', 'Alpine', 'Apollo', 'Ariel', 'Audi'].map((name, index) => ({
                    id: String(100 + index),
                    catname: name.toLowerCase(),
                    name,
                    itemsCount: 1,
                    newItemsCount: 0,
                    acceptedPicturesCount: 2,
                  })),
                },
                {
                  id: 'L',
                  character: 'L',
                  items: [
                    {
                      id: brand.id,
                      catname: brand.catname,
                      name: brand.nameText,
                      itemsCount: 2,
                      newItemsCount: 0,
                      acceptedPicturesCount: 7,
                    },
                  ],
                },
              ],
            },
          ],
        };
      }
      break;
    case 'GET /api/v3/brands/41/vehicle-types':
      return {
        items: [
          {id: 1, name: 'Passenger cars', catname: 'cars', itemsCount: 1},
          {id: 2, name: 'Trucks', catname: 'trucks', itemsCount: 0},
        ],
      };
    case 'GET /api/v3/brands/41/sections':
      return {sections: []};
    case 'POST /api/v3/items/search':
      return searchItems(body);
    case 'POST /api/v3/item-parents/search':
      if (body.options?.parentId === brand.id && body.options.item?.typeId === 'ITEM_TYPE_ENGINE') {
        return {
          items: [{itemId: delta.id, catname: 'delta', item: {...delta, nameHtml: 'Delta engine', hasText: true}}],
        };
      }
      break;
    case 'POST /api/v3/pictures/search':
      if (body?.options?.pictureItem?.itemParentCacheAncestor?.parentId === brand.id && body.fields?.path) {
        return {
          items: [{...picture, path: [], thumbMedium: picture.previewLarge}],
          paginator: {pageCount: 1, current: 1, totalItemCount: 1},
        };
      }
      if (
        body.order === 'ORDER_PERSPECTIVES' &&
        (body.options?.pictureItem?.itemId === delta.id ||
          body.options?.pictureItem?.itemParentCacheAncestor?.parentId === delta.id)
      ) {
        return {items: [{...picture, thumbMedium: picture.previewLarge}]};
      }
      if (body?.options?.pictureItem?.itemParentCacheAncestor?.parentId === brand.id) {
        return {items: [], paginator: {totalItemCount: 7}};
      }
      break;
    case 'GET /api/v3/pictures/tx7abc/canonical-route':
      return {route: []};
    case 'POST /api/v3/pictures/lookup':
      if (body?.options?.identity === picture.identity && body.fields?.previewLarge) return picture;
      break;
    case 'POST /api/v3/pictures/9007199254740997/views':
      return {};
    case 'POST /api/v3/picture-items/search':
      if (body?.options?.pictureId === picture.id) return {items: []};
      break;
    case 'GET /api/v3/moderation/vote-templates':
    case 'GET /api/v3/pictures/perspectives':
    case 'GET /api/v3/items/vehicle-types':
    case 'GET /api/v3/catalogue/links':
      return {items: []};
    case 'GET /api/v3/vehicle-rankings/menu':
      return {
        ratings: ['fastest', 'slowest'].map((catname) => ({catname, name: 'most/' + catname})),
        vehicleTypes: [
          {
            catname: 'buses',
            nameRp: 'car-type-rp/bus',
            childs: [{catname: 'double-deckers', nameRp: 'car-type-rp/2-floor-bus', childs: []}],
          },
        ],
        years: [
          {catname: '', name: 'mosts/period/all-time'},
          {catname: '2020-25', name: 'mosts/period/2020-25'},
        ],
      };
    case 'GET /api/v3/vehicle-rankings/items':
      if (url.searchParams.get('language') !== 'en') break;
      switch (url.searchParams.get('ratingCatname')) {
        case 'fastest':
          return {items: [{item: delta, valueHtml: '215', unitId: '8'}]};
        case 'slowest':
          return {items: [{item: saab, valueHtml: '155', unitId: '0'}]};
      }
  }
}
