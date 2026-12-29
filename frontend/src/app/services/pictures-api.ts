import type {PicturePatch} from '@grpc/http-types';
import type {
  CreatePictureItemRequest,
  DeletePictureItemRequest,
  GalleryRequest,
  GalleryResponse,
  Newbox,
  NewboxRequest,
  Picture,
  PictureCrop,
  PictureItem,
  PictureItems,
  PictureItemsRequest,
  PictureItemType,
  PicturesList,
  PicturesRequest,
  SetPictureItemItemIDRequest,
  UpdatePictureRequest,
} from '@grpc/models';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';

import {API_ORIGIN} from './api-origin';
import {JsonApi} from './json-api';
import {jsonQueryParams} from './json-query';

function cropQuery({left, top, width, height}: PictureCrop) {
  return {left, top, width, height};
}

function itemPath(pictureId: string, type: PictureItemType, itemId: string) {
  return 'pictures/' + encodeURIComponent(pictureId) + '/items/' + type + '/' + encodeURIComponent(itemId);
}

@Service()
export class PicturesApi {
  readonly #api = inject(JsonApi);
  readonly #base = inject(API_ORIGIN) + '/api/v3/';
  readonly #http = inject(HttpClient);

  private search<T>(path: string, body: object) {
    return this.#http.post<T>(this.#base + path, body, {transferCache: false});
  }

  getPicture(request: PicturesRequest) {
    return this.search<Picture>('pictures/lookup', request);
  }
  getPictureById(id: string) {
    return this.#api.get<Picture>('pictures/' + encodeURIComponent(id));
  }
  getPictures(request: PicturesRequest) {
    return this.search<PicturesList>('pictures/search', request);
  }
  getGallery(request: GalleryRequest) {
    return this.search<GalleryResponse>('pictures/gallery', request);
  }
  getNewbox(request: NewboxRequest) {
    const {date, language, page} = request;
    return this.#api.get<Newbox>('pictures/newbox', {date: date ?? undefined, language, page});
  }
  getPictureItem(pictureId: string, typeId: PictureItemType, itemId: string) {
    return this.#api.get<PictureItem>(itemPath(pictureId, typeId, itemId));
  }
  getPictureItems(request: PictureItemsRequest) {
    return this.search<PictureItems>('picture-items/search', request);
  }
  createPictureItem(request: CreatePictureItemRequest) {
    const {itemId, type, perspectiveId} = request;
    return this.#http.post(this.#base + 'pictures/' + encodeURIComponent(request.pictureId) + '/items', {
      itemId,
      type,
      perspectiveId,
    });
  }
  deletePictureItem(request: DeletePictureItemRequest) {
    return this.#http.delete(this.#base + itemPath(request.pictureId, request.type, request.itemId));
  }
  setPictureItemItemID(request: SetPictureItemItemIDRequest) {
    const {pictureId, type, itemId, newItemId, perspectiveId, expectedPerspectiveId} = request;
    return this.#http.post(this.#base + itemPath(pictureId, type, itemId) + '/transfer', {
      newItemId,
      perspectiveId,
      expectedPerspectiveId,
    });
  }
  updatePictureItem(
    link: Pick<PictureItem, 'itemId' | 'pictureId' | 'type'>,
    body: {crop: PictureCrop} | {perspectiveId: number},
    expected: {expectedCrop: PictureCrop} | {expectedPerspectiveId: number},
  ) {
    return this.#http.patch(this.#base + itemPath(link.pictureId, link.type, link.itemId), body, {
      params: jsonQueryParams('expectedCrop' in expected ? {expectedCrop: cropQuery(expected.expectedCrop)} : expected),
    });
  }
  updatePicture(id: string, body: PicturePatch, expectedCrop?: NonNullable<UpdatePictureRequest['expectedCrop']>) {
    return this.#http.patch(this.#base + 'pictures/' + encodeURIComponent(id), body, {
      params: jsonQueryParams({expectedCrop: expectedCrop && cropQuery(expectedCrop)}),
    });
  }
}
