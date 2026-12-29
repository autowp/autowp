import type {Picture} from '@grpc/models';

import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {
  ItemParentCacheListOptions,
  PictureFields,
  PictureItemListOptions,
  PictureListOptions,
  PicturePathRequest,
  PicturesRequest,
  PictureStatus,
} from '@grpc/models';
import {LanguageService} from '@services/language';
import {PicturesApi} from '@services/pictures-api';
import {errorMessage} from 'app/api-error';
import {map} from 'rxjs';

import {chunkBy} from '../../../chunk';
import {Thumbnail} from '../../../thumbnail/thumbnail/thumbnail';
import {CatalogueService} from '../../catalogue-service';

interface PictureRoute {
  picture: Picture;
  route: string[];
}

@Component({
  selector: 'app-catalogue-index-pictures',
  imports: [Thumbnail],
  templateUrl: './catalogue-index-pictures.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueIndexPictures {
  readonly #picturesApi = inject(PicturesApi);
  readonly #languageService = inject(LanguageService);
  readonly #catalogue = inject(CatalogueService);

  readonly itemID = input.required<string>();

  protected readonly picturesResource = rxResource({
    params: () => this.itemID(),
    stream: ({params: itemId}) =>
      this.#picturesApi
        .getPictures(
          PicturesRequest.create({
            fields: PictureFields.create({
              commentsCount: true,
              moderVote: true,
              nameHtml: true,
              nameText: true,
              path: PicturePathRequest.create({parentId: itemId}),
              thumbMedium: true,
              views: true,
              votes: true,
            }),
            language: this.#languageService.language,
            limit: 12,
            options: PictureListOptions.create({
              pictureItem: PictureItemListOptions.create({
                itemParentCacheAncestor: ItemParentCacheListOptions.create({parentId: itemId}),
              }),
              status: PictureStatus.PICTURE_STATUS_ACCEPTED,
            }),
            order: PicturesRequest.Order.ORDER_LIKES,
          }),
        )
        .pipe(
          map((response) => {
            const pictures: PictureRoute[] = response.items.map((pic) => ({
              picture: pic,
              route: this.#catalogue.picturePathToRoute(pic),
            }));

            return chunkBy(pictures, 4);
          }),
        ),
  });

  protected readonly errorMessage = errorMessage;
}
