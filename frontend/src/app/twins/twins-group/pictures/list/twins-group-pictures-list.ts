import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, effect, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {PictureFields, PictureListOptions, PicturesRequest, PictureStatus} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {itemContentPictures} from 'app/picture/picture-page-support';

import {Paginator} from '../../../../paginator/paginator/paginator';
import {Thumbnail} from '../../../../thumbnail/thumbnail/thumbnail';
import {TwinsGroup} from '../../twins-group';

@Component({
  selector: 'app-twins-group-pictures-list',
  imports: [ResourceStatus, Paginator, Thumbnail],
  templateUrl: './twins-group-pictures-list.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TwinsGroupPicturesList {
  readonly #authenticated = inject(AuthService).authenticated;
  readonly #pageEnv = inject(PageEnvService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);

  protected readonly groupData = inject(TwinsGroup).groupData;

  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });

  protected readonly picturesResource = rxResource({
    id: `twins-group-pictures-list-data-${this.groupData()?.id ?? ''}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      const id = this.groupData()?.id;
      return id ? authenticatedParams(this.#authenticated(), {id, page: this.page()}) : undefined;
    },
    stream: ({params: {id, page}}) =>
      this.#picturesClient.getPictures(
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
          language: this.#languageService.language,
          limit: 24,
          options: new PictureListOptions({
            pictureItem: itemContentPictures(id).pictureItem,
            status: PictureStatus.PICTURE_STATUS_ACCEPTED,
          }),
          order: PicturesRequest.Order.ORDER_PERSPECTIVES,
          page,
          paginator: true,
        }),
      ),
  });

  constructor() {
    effect(() => {
      const group = this.groupData();
      if (!group) return;
      this.#pageEnv.set({
        pageId: PageId.TWINS_GROUP_PICTURES,
        title: $localize`All pictures of ${group.nameText}`,
      });
    });
  }
}
