const section = {id: '14', name: 'Vehicle identification', topicsCount: 1, messagesCount: 3};
const topic = {id: '57', themeId: '14', name: 'Identify this prototype', status: 'closed'};
const vehicle = {
  id: '42',
  catname: 'delta',
  itemTypeId: 'ITEM_TYPE_VEHICLE',
  nameHtml: 'Lancia Delta',
  nameText: 'Lancia Delta',
  specsRoute: [],
  childsCounts: [],
  otherNames: ['Saab-Lancia 600'],
  hasSpecs: true,
  attrZoneId: '1',
  engineItemId: '0',
};
const specification = {html: '<p>Wheelbase 2475 mm</p>'};
const user = {
  id: '84',
  identity: 'test-photographer',
  name: 'Test Photographer',
  picturesAdded: 2,
  picturesAcceptedCount: 2,
  contacts: [],
  specsWeight: 1,
};
const image = {src: '/favicons/favicon-32x32.png', width: 32, height: 32, filesize: 400};
const slides = ['tx7abc', 'tx7abd'].map((identity, index) => ({
  id: String(701 + index),
  identity,
  nameHtml: 'Prototype ' + (index + 1),
  nameText: 'Prototype ' + (index + 1),
  image,
  imageGallery: image,
  imageGalleryFull: image,
  width: 32,
  height: 32,
  pictureItems: {items: []},
  votes: {positive: 4, negative: 1, value: 0},
}));

export function communityResponse(method, url, body) {
  switch (method + ' ' + url.pathname) {
    case 'GET /api/v3/items/61':
      return {
        id: '61',
        itemTypeId: 'ITEM_TYPE_FACTORY',
        nameHtml: 'Turin plant',
        nameText: 'Turin plant',
        relatedGroupPictures: [{nameHtml: vehicle.nameHtml, route: ['/lancia', 'delta']}],
      };
    case 'GET /api/v3/items/62':
      return {
        id: '62',
        itemTypeId: 'ITEM_TYPE_MUSEUM',
        nameHtml: 'Design museum',
        description: 'Historic prototypes on display',
      };
    case 'POST /api/v3/categories/paths/resolve':
      if (body.catname === 'hatchbacks')
        return {
          path: [
            {
              catname: 'hatchbacks',
              itemId: '51',
              parentId: '0',
              item: {
                id: '51',
                catname: 'hatchbacks',
                itemTypeId: 'ITEM_TYPE_CATEGORY',
                nameHtml: 'European hatchbacks',
                nameText: 'European hatchbacks',
              },
            },
          ],
        };
      break;
    case 'GET /api/v3/pictures/newbox':
      if (url.searchParams.get('date.year') === '2026') {
        if (url.searchParams.get('date.day') === '24')
          return {
            currentDate: {year: 2026, month: 12, day: 24},
            currentCount: 1,
            nextDate: {year: 2026, month: 12, day: 26},
            nextCount: 1,
            groups: [{type: 'pictures', pictures: [{...slides[1], thumbMedium: image}]}],
          };
        return {
          currentDate: {year: 2026, month: 12, day: 26},
          currentCount: 1,
          prevDate: {year: 2026, month: 12, day: 24},
          prevCount: 1,
          groups: [{type: 'item', item: vehicle, pictures: [{...slides[0], thumbMedium: image}], totalPictures: 1}],
        };
      }
      break;
    case 'POST /api/v3/pictures/search': {
      const perspective = body.options?.pictureItem?.perspectiveId;
      if ([9, 18].includes(perspective) && body.options.status === 'PICTURE_STATUS_ACCEPTED') {
        return {
          items: [
            {
              ...slides[0],
              nameHtml: perspective === 9 ? 'Cutaway illustration' : 'Overhead prototype',
              thumbMedium: image,
            },
          ],
        };
      }
      break;
    }
    case 'GET /api/v3/ratings/users/pictures':
      return {users: [{userId: '84', volume: '137', weight: 1}]};
    case 'GET /api/v3/ratings/users/comments':
      return {users: [{userId: '84', volume: '42', weight: 1}]};
    case 'GET /api/v3/events':
      if (url.searchParams.get('articleId') === '13')
        return {
          items: [
            {
              userId: '84',
              items: [],
              pictures: [],
              description: 'Updated road test',
              articles: [{id: '13', name: 'Road test', catname: 'test-drive'}],
            },
          ],
        };
      break;
    case 'GET /api/v3/donations/vehicle-of-the-day':
      return {
        dates: [
          {date: '2027-01-03T12:00:00Z', free: true},
          {date: '2027-01-04T12:00:00Z', free: false},
        ],
        sum: 500,
      };
    case 'GET /api/v3/forums/sections':
      return {items: url.searchParams.get('themeId') === '0' ? [section] : []};
    case 'GET /api/v3/forums/sections/14':
      return section;
    case 'GET /api/v3/forums/topics':
      if (url.searchParams.get('themeId') === '14') return {items: [topic]};
      break;
    case 'GET /api/v3/forums/topics/57':
      return topic;
    case 'POST /api/v3/catalogue/paths/resolve':
      if (body.brand === 'lancia' && body.path === 'delta') {
        return {
          brand: {id: '41', catname: 'lancia', nameHtml: 'Lancia'},
          path: [{catname: 'delta', itemId: vehicle.id, item: vehicle}],
        };
      }
      break;
    case 'GET /api/v3/items/85':
      return {
        id: '85',
        itemTypeId: 'ITEM_TYPE_PERSON',
        nameHtml: 'Studio photographer',
        nameText: 'Studio photographer',
      };
    case 'GET /api/v3/items/52':
      return {
        id: '52',
        itemTypeId: 'ITEM_TYPE_TWINS',
        nameHtml: 'Delta and 600',
        nameText: 'Delta and 600',
        hasChildSpecs: true,
      };
    case 'GET /api/v3/items/42':
      return vehicle;
    case 'GET /api/v3/items/42/specifications':
    case 'GET /api/v3/items/42/child-specifications':
      return specification;
    case 'POST /api/v3/pictures/gallery':
      if (slides.some((slide) => slide.identity === body.pictureIdentity)) {
        return {items: slides, count: slides.length, page: 1, pages: 1, status: 'PICTURE_STATUS_ACCEPTED'};
      }
      break;
    case 'GET /api/v3/users/lookup':
      if (url.searchParams.get('identity') === user.identity) return user;
      break;
    case 'GET /api/v3/users/84/achievements':
      return {items: [{code: 'picture-inspector-bronze'}], progress: []};
    case 'GET /api/v3/votings/37':
      return {
        id: 37,
        name: 'Choose a prototype',
        text: 'Which design?',
        canVote: false,
        variants: [{id: 81, name: 'Coupe', votes: 4, percent: 100, isMax: true}],
      };
    case 'GET /api/v3/voting-variants/81/voters':
      return url.searchParams.get('afterUserId') === '84'
        ? {userIds: ['85'], nextAfterUserId: '0'}
        : {userIds: ['84'], nextAfterUserId: '84'};
  }
}
