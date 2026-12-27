import type {Signal} from '@angular/core';
import type {PictureItemType} from '@grpc/spec.pb';

import {effect, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {PictureFields, PictureItemListOptions, PictureListOptions, PicturesRequest, PictureStatus} from '@grpc/spec.pb';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PicturesApi} from '@services/pictures-api';
import {pageNumber} from '@utils/route-param';

import {syncPage} from '../paginator/sync-page';

export function perspectivePictures(
  currentPage: Signal<number>,
  {id, limit, perspectiveId, typeId}: {id: string; limit: number; perspectiveId: number; typeId?: PictureItemType},
) {
  const auth = inject(AuthService);
  const route = inject(ActivatedRoute);
  const sync = syncPage();
  const picturesClient = inject(PicturesApi);
  const languageService = inject(LanguageService);
  const resource = rxResource({
    id: `${id}-${pageNumber(route.snapshot.queryParamMap.getAll('page'))}-${auth.authenticated() === undefined ? 'pending' : (auth.account() ?? 'guest')}-${auth.roles()?.join('-') ?? ''}`,
    params: () =>
      authenticatedParams(auth.authenticated(), {page: currentPage(), account: auth.account(), roles: auth.roles()}),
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
  effect(() => {
    if (resource.status() === 'resolved') sync(currentPage(), resource.value()?.paginator?.current);
  });
  return resource;
}
