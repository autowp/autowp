import type {
  CreatePictureItemRequest,
  DeletePictureItemRequest,
  GalleryRequest,
  NewboxRequest,
  PictureCrop,
  PictureItemsRequest,
  PictureLicense,
  PicturesRequest,
  PictureStatus,
  SetPictureItemItemIDRequest,
} from '@grpc/spec.pb';

import {HttpClient} from '@angular/common/http';
import {inject, Service} from '@angular/core';
import {
  GalleryResponse,
  Newbox,
  Picture,
  PictureItem,
  PictureItems,
  PictureItemType,
  PicturesList,
} from '@grpc/spec.pb';
import {map} from 'rxjs';

import {API_ORIGIN} from './api-origin';
import {JsonApi} from './json-api';
import {jsonQueryParams} from './json-query';
import * as models from './picture-json';

type PicturePatch = Partial<
  Pick<Picture.AsProtobufJSON, 'copyrights' | 'crop' | 'point' | 'sourceUrl' | 'specialName' | 'takenDate'>
> & {
  license?: PictureLicense;
  status?: PictureStatus;
};
type Crop = PictureCrop.AsProtobufJSON;

function cropQuery({left, top, width, height}: Crop) {
  return {left, top, width, height};
}

function itemPath(pictureId: string, type: PictureItemType, itemId: string) {
  return (
    'pictures/' + encodeURIComponent(pictureId) + '/items/' + PictureItemType[type] + '/' + encodeURIComponent(itemId)
  );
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
    return this.search<Picture.AsProtobufJSON>('pictures/lookup', request.toProtobufJSON()).pipe(
      map((value) => new Picture(models.picture(value))),
    );
  }
  getPictureById(id: string) {
    return this.#api
      .get<Picture.AsProtobufJSON>('pictures/' + encodeURIComponent(id))
      .pipe(map((value) => new Picture(models.picture(value))));
  }
  getPictures(request: PicturesRequest) {
    return this.search<PicturesList.AsProtobufJSON>('pictures/search', request.toProtobufJSON()).pipe(
      map((value) => new PicturesList(models.picturesList(value))),
    );
  }
  getGallery(request: GalleryRequest) {
    return this.search<GalleryResponse.AsProtobufJSON>('pictures/gallery', request.toProtobufJSON()).pipe(
      map((value) => new GalleryResponse(models.galleryResponse(value))),
    );
  }
  getNewbox(request: NewboxRequest) {
    const {date, language, page} = request;
    return this.#api
      .get<Newbox.AsProtobufJSON>('pictures/newbox', {date: date && {...date.toObject()}, language, page})
      .pipe(map((value) => new Newbox(models.newbox(value))));
  }
  getPictureItem(pictureId: string, typeId: PictureItemType, itemId: string) {
    return this.#api
      .get<PictureItem.AsProtobufJSON>(itemPath(pictureId, typeId, itemId))
      .pipe(map((value) => new PictureItem(models.pictureItem(value))));
  }
  getPictureItems(request: PictureItemsRequest) {
    return this.search<PictureItems.AsProtobufJSON>('picture-items/search', request.toProtobufJSON()).pipe(
      map((value) => new PictureItems(models.pictureItems(value))),
    );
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
    body: {crop: Crop} | {perspectiveId: number},
    expected: {expectedCrop: Crop} | {expectedPerspectiveId: number},
  ) {
    return this.#http.patch(this.#base + itemPath(link.pictureId, link.type, link.itemId), body, {
      params: jsonQueryParams('expectedCrop' in expected ? {expectedCrop: cropQuery(expected.expectedCrop)} : expected),
    });
  }
  updatePicture(id: string, body: PicturePatch, expectedCrop?: Crop) {
    return this.#http.patch(this.#base + 'pictures/' + encodeURIComponent(id), body, {
      params: jsonQueryParams({expectedCrop: expectedCrop && cropQuery(expectedCrop)}),
    });
  }
}
