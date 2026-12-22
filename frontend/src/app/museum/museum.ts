import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  CommentsType,
  ItemFields,
  ItemLinkListOptions,
  ItemLinksRequest,
  ItemRequest,
  ItemType,
  PictureFields,
  PictureItemListOptions,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/spec.pb';
import {ItemsClient, PicturesClient} from '@grpc/spec.pbsc';
import {authenticatedParams, AuthService, Role} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {errorMessage, isNotFoundError, notFoundError} from 'app/grpc';
import {RemarkModule} from 'ngx-remark';
import {map, of, switchMap} from 'rxjs';

import {Comments} from '../comments/comments/comments';
import {Thumbnail} from '../thumbnail/thumbnail/thumbnail';
import {MuseumMap} from './map/museum-map';
@Component({
  selector: 'app-museum',
  imports: [RouterLink, Comments, Thumbnail, RemarkModule, MuseumMap, ResourceStatus],
  templateUrl: './museum.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Museum {
  readonly #auth = inject(AuthService);
  readonly #route = inject(ActivatedRoute);
  readonly #notFound = inject(NotFoundService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #pageEnv = inject(PageEnvService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);

  protected readonly museumModer = this.#auth.hasRole(Role.CARS_MODER);

  readonly #itemID = toSignal(this.#route.paramMap.pipe(map((params) => params.get('id') ?? '')), {
    requireSync: true,
  });

  protected readonly itemResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `museum-item-${this.#itemID()}`,
    params: () => this.#itemID(),
    stream: ({params: id}) =>
      this.#itemsClient
        .item(
          new ItemRequest({
            fields: new ItemFields({
              description: true,
              location: true,
              nameHtml: true,
              nameText: true,
            }),
            id,
            language: this.#languageService.language,
          }),
        )
        .pipe(switchMap((item) => (item.itemTypeId === ItemType.ITEM_TYPE_MUSEUM ? of(item) : notFoundError()))),
  });

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that, so the chained resources and template below don't blow up on a
  // non-NOT_FOUND itemResource error (surfaced generically by the template instead).
  protected readonly itemData = computed(() => (this.itemResource.hasValue() ? this.itemResource.value() : undefined));

  protected readonly linksResource = rxResource({
    id: `museum-links-${this.#itemID()}`,
    params: () => this.itemData()?.id,
    stream: ({params: itemId}) =>
      this.#itemsClient.getItemLinks(new ItemLinksRequest({options: new ItemLinkListOptions({itemId})})),
  });

  protected readonly picturesResource = rxResource({
    id: `museum-pictures-${this.#itemID()}${this.#auth.authenticated() ? '-auth' : ''}`,
    params: () => {
      const itemId = this.itemData()?.id;
      return itemId === undefined ? undefined : authenticatedParams(this.#auth.authenticated(), {itemId});
    },
    stream: ({params: {itemId}}) =>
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
          limit: 20,
          options: new PictureListOptions({
            pictureItem: new PictureItemListOptions({itemId}),
            status: PictureStatus.PICTURE_STATUS_ACCEPTED,
          }),
          order: PicturesRequest.Order.ORDER_LIKES,
          paginator: false,
        }),
      ),
  });

  protected readonly CommentsType = CommentsType;

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (isNotFoundError(this.itemResource.error())) {
        this.#notFound.report();
        return;
      }

      const item = this.itemData();
      if (item) {
        this.#pageEnv.set({
          pageId: PageId.MUSEUM,
          title: item.nameText,
        });
      }
    });
  }
}
