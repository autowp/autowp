import type {OnInit} from '@angular/core';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemsRequest,
  ItemType,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
  PreviewPicturesRequest,
} from '@grpc/models';
import {AuthService} from '@services/auth-service';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {pageNumber} from '@utils/route-param';
import {errorMessage} from 'app/api-error';

import {ItemCard} from '../../item/item/item-card';
import {Paginator} from '../../paginator/paginator/paginator';
@Component({
  selector: 'app-cars-deteless',
  imports: [RouterLink, Paginator, ItemCard],
  templateUrl: './cars-dateless.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CarsDateless implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);
  readonly #auth = inject(AuthService);

  // Folded into dataResource's id and params: the list carries the per-user canEditSpecs, and a
  // server-side render is anonymous. Without this, hydration adopts the anonymous cached list on
  // the id string alone and never refetches once auth resolves. See CatalogueIndex.
  readonly #authenticated = this.#auth.authenticated;

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  protected readonly dataResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `cars-dateless-page${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      if (this.#authenticated() === undefined) return undefined;
      return {authenticated: this.#authenticated(), page: this.page()};
    },
    stream: ({params: {page}}) =>
      this.#itemsApi.list(
        ItemsRequest.create({
          fields: ItemFields.create({
            canEditSpecs: true,
            categories: ItemsRequest.create({
              fields: ItemFields.create({nameHtml: true}),
            }),
            childsCount: true,
            description: true,
            design: true,
            route: true,
            nameDefault: true,
            nameHtml: true,
            previewPictures: PreviewPicturesRequest.create({
              pictures: PicturesRequest.create({
                options: PictureListOptions.create({
                  status: PictureStatus.PICTURE_STATUS_ACCEPTED,
                  pictureItem: PictureItemListOptions.create({typeId: PictureItemType.PICTURE_ITEM_CONTENT}),
                }),
              }),
            }),
            twins: ItemsRequest.create(),
          }),
          language: this.#languageService.language,
          limit: 10,
          options: ItemListOptions.create({
            dateless: true,
            typeId: ItemType.ITEM_TYPE_VEHICLE,
          }),
          order: ItemsRequest.Order.AGE,
          page,
        }),
      ),
  });

  protected readonly errorMessage = errorMessage;

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.CATALOGUE_CARS});
  }
}
