import type {Signal} from '@angular/core';
import type {Item} from '@grpc/models';

import {inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {PictureFields, PictureItemListOptions, PictureListOptions, PicturesRequest, PictureStatus} from '@grpc/models';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PicturesApi} from '@services/pictures-api';
import {pageNumber} from '@utils/route-param';
import {map} from 'rxjs';

export function placePictures(kind: 'factory' | 'museum', routeID: Signal<string>, item: Signal<Item | undefined>) {
  const client = inject(PicturesApi);
  const language = inject(LanguageService);
  const authenticated = inject(AuthService).authenticated;
  const page = toSignal(inject(ActivatedRoute).queryParamMap.pipe(map((params) => pageNumber(params.getAll('page')))), {
    requireSync: true,
  });

  return rxResource({
    id: `${kind}-pictures-${routeID()}-${page()}${authenticated() ? '-auth' : ''}`,
    params: () => {
      const itemId = item()?.id;
      return itemId === undefined ? undefined : authenticatedParams(authenticated(), {itemId, page: page()});
    },
    stream: ({params: {itemId, page}}) =>
      client.getPictures(
        PicturesRequest.create({
          fields: PictureFields.create({
            commentsCount: true,
            moderVote: true,
            nameHtml: true,
            nameText: true,
            thumbMedium: true,
            views: true,
            votes: true,
          }),
          language: language.language,
          limit: kind === 'factory' ? 24 : 20,
          page,
          options: PictureListOptions.create({
            pictureItem: PictureItemListOptions.create({itemId}),
            status: PictureStatus.PICTURE_STATUS_ACCEPTED,
          }),
          order: kind === 'factory' ? PicturesRequest.Order.ORDER_CREATED_AT_DESC : PicturesRequest.Order.ORDER_LIKES,
          paginator: true,
        }),
      ),
  });
}
