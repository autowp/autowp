import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, effect, inject, input} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {
  ItemFields,
  ItemLinkListOptions,
  ItemLinksRequest,
  ItemRequest,
  ItemType,
  PictureFields,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/spec.pb';
import {ItemsClient, PicturesClient} from '@grpc/spec.pbsc';
import {AuthService, Role} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {requireRouteParent} from '@utils/require-route-parent';
import {errorMessage, isNotFoundError, notFoundError} from 'app/grpc';
import {RemarkModule} from 'ngx-remark';
import {catchError, map, of, switchMap} from 'rxjs';

import {Paginator} from '../../../paginator/paginator/paginator';
import {Thumbnail} from '../../../thumbnail/thumbnail/thumbnail';
@Component({
  selector: 'app-persons-person-info',
  imports: [Paginator, Thumbnail, RemarkModule],
  templateUrl: './persons-person-info.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PersonsPersonInfo {
  readonly #notFound = inject(NotFoundService);
  readonly #route = inject(ActivatedRoute);
  readonly #itemsClient = inject(ItemsClient);
  readonly #auth = inject(AuthService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);

  protected readonly isModer = this.#auth.hasRole(Role.MODER);

  readonly #itemID = toSignal(requireRouteParent(this.#route).paramMap.pipe(map((params) => params.get('id') ?? '')), {
    requireSync: true,
  });

  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });

  protected readonly itemResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `persons-person-info-item-${this.#itemID()}`,
    params: () => this.#itemID(),
    stream: ({params: id}) =>
      this.#itemsClient
        .item(
          new ItemRequest({
            fields: new ItemFields({
              description: true,
              nameText: true,
            }),
            id,
            language: this.#languageService.language,
          }),
        )
        .pipe(switchMap((item) => (item.itemTypeId === ItemType.ITEM_TYPE_PERSON ? of(item) : notFoundError()))),
  });

  protected readonly linksResource = rxResource({
    id: `persons-person-info-links-${this.#itemID()}`,
    params: () => this.#itemID(),
    stream: ({params: itemID}) =>
      this.#itemsClient.getItemLinks(new ItemLinksRequest({options: new ItemLinkListOptions({itemId: itemID})})).pipe(
        map((response) => response.items ?? []),
        catchError(() => of([])),
      ),
  });

  protected readonly authorPicturesResource = rxResource({
    id: `persons-person-info-author-pictures-${this.#itemID()}`,
    params: () => ({itemID: this.#itemID(), page: this.page()}),
    stream: ({params: {itemID, page}}) =>
      this.#picturesClient
        .getPictures(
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
            limit: 12,
            options: new PictureListOptions({
              pictureItem: new PictureItemListOptions({
                itemId: itemID,
                typeId: PictureItemType.PICTURE_ITEM_AUTHOR,
              }),
              status: PictureStatus.PICTURE_STATUS_ACCEPTED,
            }),
            order: PicturesRequest.Order.ORDER_LIKES,
            page,
            paginator: true,
          }),
        )
        .pipe(catchError(() => of(null))),
  });

  protected readonly contentPicturesResource = rxResource({
    id: `persons-person-info-content-pictures-${this.#itemID()}`,
    params: () => ({itemID: this.#itemID(), page: this.page()}),
    stream: ({params: {itemID, page}}) =>
      this.#picturesClient
        .getPictures(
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
            limit: 12,
            options: new PictureListOptions({
              pictureItem: new PictureItemListOptions({
                itemId: itemID,
                typeId: PictureItemType.PICTURE_ITEM_CONTENT,
              }),
              status: PictureStatus.PICTURE_STATUS_ACCEPTED,
            }),
            order: PicturesRequest.Order.ORDER_LIKES,
            page,
            paginator: true,
          }),
        )
        .pipe(catchError(() => of(null))),
  });

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (isNotFoundError(this.itemResource.error())) {
        this.#notFound.report();
        return;
      }

      // resource.value() throws while its resource is in an error state - hasValue() is the
      // reactive guard against that.
      if (!this.itemResource.hasValue()) {
        return;
      }

      const item = this.itemResource.value();
      this.#pageEnv.set({
        pageId: PageId.PERSON,
        title: item.nameText,
      });
    });
  }
}
