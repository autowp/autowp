export const image = {src: '/favicons/favicon-32x32.png', width: 1600, height: 900, filesize: 40000};

export function inboxPicture(id) {
  return {
    id,
    identity: 'test-' + id,
    nameText: 'Test photo ' + id,
    nameHtml: 'Test photo ' + id,
    width: 1600,
    height: 900,
    image,
    thumbMedium: image,
    ownerId: '0',
    status: 'PICTURE_STATUS_INBOX',
    license: 'PICTURE_LICENSE_ALL_RIGHTS_RESERVED',
    sourceUrl: '',
    copyrights: '',
    specialName: '',
    ipAddress: '',
    authorSuggestions: [],
    pictureItems: {items: []},
    rights: {crop: true},
    path: [],
  };
}
