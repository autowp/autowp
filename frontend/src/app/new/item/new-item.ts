import type {RouteParam} from '@utils/route-param';

import {DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, effect, inject, input} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemParentCacheListOptions,
  ItemRequest,
  PictureFields,
  PictureItemListOptions,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/spec.pb';
import {ItemsClient, PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {parseStringToGrpcDate} from '@services/utils';
import {errorMessage} from 'app/grpc';
import {map} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {Thumbnail} from '../../thumbnail/thumbnail/thumbnail';

@Component({
  selector: 'app-new-item',
  imports: [RouterLink, Paginator, DatePipe, Thumbnail],
  templateUrl: './new-item.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class NewItem {
  readonly #authenticated = inject(AuthService).authenticated;
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);

  readonly #itemID = toSignal(this.#route.paramMap.pipe(map((params) => params.get('item_id') ?? '')), {
    requireSync: true,
  });

  readonly date = input<null | string, RouteParam>(null, {
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? null,
  });

  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });

  protected readonly itemResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    // Suffixed with the item id read once at construction time - a static id would let a second
    // instance of this component, created by navigating away and to a different item's page
    // before Angular's whenStable() ever resolves, match TransferState's still-present entry
    // from the first item and seed itself with the wrong data.
    id: `new-item-detail-${this.#itemID()}`,
    params: () => this.#itemID(),
    stream: ({params: itemID}) =>
      this.#itemsClient.item(
        new ItemRequest({
          fields: new ItemFields({
            nameHtml: true,
            nameText: true,
          }),
          id: itemID,
          language: this.#languageService.language,
        }),
      ),
  });

  protected readonly picturesResource = rxResource({
    id: `new-item-detail-pictures-${this.#itemID()}${this.#authenticated() ? '-auth' : ''}`,
    params: () =>
      authenticatedParams(this.#authenticated(), {date: this.date(), itemID: this.#itemID(), page: this.page()}),
    stream: ({params: {date, itemID, page}}) =>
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
            acceptDate: date ? parseStringToGrpcDate(date) : undefined,
            pictureItem: new PictureItemListOptions({
              itemParentCacheAncestor: new ItemParentCacheListOptions({parentId: itemID}),
            }),
            status: PictureStatus.PICTURE_STATUS_ACCEPTED,
          }),
          order: PicturesRequest.Order.ORDER_CREATED_AT_DESC,
          page,
          paginator: true,
        }),
      ),
  });

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      // resource.value() throws while its resource is in an error state - hasValue() is the
      // reactive guard against that, so a non-NOT_FOUND error (surfaced generically by the
      // template instead) doesn't blow up this effect.
      if (!this.itemResource.hasValue()) {
        return;
      }

      const item = this.itemResource.value();
      this.#pageEnv.set({
        pageId: PageId.ITEM_NEW_CHILD,
        title: item.nameText,
      });
    });
  }
}
