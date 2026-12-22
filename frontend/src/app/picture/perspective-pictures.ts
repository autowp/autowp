import type {Signal} from '@angular/core';
import type {PictureItemType} from '@grpc/spec.pb';

import {inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {PictureFields, PictureItemListOptions, PictureListOptions, PicturesRequest, PictureStatus} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';

export function perspectivePictures(
  currentPage: Signal<number>,
  {id, limit, perspectiveId, typeId}: {id: string; limit: number; perspectiveId: number; typeId?: PictureItemType},
) {
  const authenticated = inject(AuthService).authenticated;
  const picturesClient = inject(PicturesClient);
  const languageService = inject(LanguageService);
  return rxResource({
    id: `${id}${authenticated() ? '-auth' : ''}`,
    params: () => authenticatedParams(authenticated(), {page: currentPage()}),
    stream: ({params: {page}}) =>
      picturesClient.getPictures(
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
          language: languageService.language,
          limit,
          options: new PictureListOptions({
            pictureItem: new PictureItemListOptions({
              perspectiveId,
              typeId,
            }),
            status: PictureStatus.PICTURE_STATUS_ACCEPTED,
          }),
          order: PicturesRequest.Order.ORDER_ACCEPT_DATETIME_DESC,
          page,
          paginator: true,
        }),
      ),
  });
}
