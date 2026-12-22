import type {OnInit} from '@angular/core';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemsRequest,
  PictureItemListOptions,
  PictureItemType,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
  PreviewPicturesRequest,
} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {errorMessage} from 'app/grpc';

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
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  readonly #auth = inject(AuthService);

  // Folded into dataResource's id and params: the list carries the per-user canEditSpecs, and a
  // server-side render is anonymous. Without this, hydration adopts the anonymous cached list on
  // the id string alone and never refetches once auth resolves. See CatalogueIndex.
  readonly #authenticated = this.#auth.authenticated;

  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });

  protected readonly dataResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `cars-dateless-page${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      if (this.#authenticated() === undefined) return undefined;
      return {authenticated: this.#authenticated(), page: this.page()};
    },
    stream: ({params: {page}}) =>
      this.#itemsClient.list(
        new ItemsRequest({
          fields: new ItemFields({
            canEditSpecs: true,
            categories: new ItemsRequest({
              fields: new ItemFields({nameHtml: true}),
            }),
            childsCount: true,
            description: true,
            design: true,
            engineVehicles: new ItemsRequest({
              fields: new ItemFields({nameHtml: true, route: true}),
            }),
            route: true,
            nameDefault: true,
            nameHtml: true,
            previewPictures: new PreviewPicturesRequest({
              pictures: new PicturesRequest({
                options: new PictureListOptions({
                  status: PictureStatus.PICTURE_STATUS_ACCEPTED,
                  pictureItem: new PictureItemListOptions({typeId: PictureItemType.PICTURE_ITEM_CONTENT}),
                }),
              }),
            }),
            twins: new ItemsRequest(),
          }),
          language: this.#languageService.language,
          limit: 10,
          options: new ItemListOptions({
            dateless: true,
          }),
          order: ItemsRequest.Order.AGE,
          page,
        }),
      ),
  });

  protected readonly errorMessage = errorMessage;

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.HOME});
  }
}
