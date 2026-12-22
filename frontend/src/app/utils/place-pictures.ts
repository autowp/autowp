import type {Signal} from '@angular/core';
import type {Item} from '@grpc/spec.pb';

import {inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {PictureFields, PictureItemListOptions, PictureListOptions, PicturesRequest, PictureStatus} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {map} from 'rxjs';

export function placePictures(kind: 'factory' | 'museum', routeID: Signal<string>, item: Signal<Item | undefined>) {
  const client = inject(PicturesClient);
  const language = inject(LanguageService);
  const authenticated = inject(AuthService).authenticated;
  const page = toSignal(
    inject(ActivatedRoute).queryParamMap.pipe(
      map((params) => {
        const value = Number(params.get('page'));
        return Number.isInteger(value) && value > 0 && value <= 0xff_ff_ff_ff ? value : 1;
      }),
    ),
    {requireSync: true},
  );

  return rxResource({
    id: `${kind}-pictures-${routeID()}-${page()}${authenticated() ? '-auth' : ''}`,
    params: () => {
      const itemId = item()?.id;
      return itemId === undefined ? undefined : authenticatedParams(authenticated(), {itemId, page: page()});
    },
    stream: ({params: {itemId, page}}) =>
      client.getPictures(
        new PicturesRequest({
          fields: new PictureFields({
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
          options: new PictureListOptions({
            pictureItem: new PictureItemListOptions({itemId}),
            status: PictureStatus.PICTURE_STATUS_ACCEPTED,
          }),
          order: kind === 'factory' ? PicturesRequest.Order.ORDER_CREATED_AT_DESC : PicturesRequest.Order.ORDER_LIKES,
          paginator: true,
        }),
      ),
  });
}
