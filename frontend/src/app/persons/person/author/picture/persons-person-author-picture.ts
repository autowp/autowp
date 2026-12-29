import {ChangeDetectionStrategy, Component, computed, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {CommentsType, PictureItemListOptions, PictureItemType, PicturesRequest} from '@grpc/models';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageId} from '@services/page-id';
import {PicturesApi} from '@services/pictures-api';
import {requireRouteParent} from '@utils/require-route-parent';
import {errorMessage, notFoundError} from 'app/api-error';
import {bindPicturePage, picturePageRequest} from 'app/picture/picture-page-support';
import {map} from 'rxjs';

import {Comments} from '../../../../comments/comments/comments';
import {PictureDetails} from '../../../../picture/picture-details';
@Component({
  selector: 'app-persons-person-author-picture',
  imports: [Comments, PictureDetails],
  templateUrl: './persons-person-author-picture.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class PersonsPersonAuthorPicture {
  readonly #route = inject(ActivatedRoute);
  readonly #picturesApi = inject(PicturesApi);
  readonly #languageService = inject(LanguageService);
  readonly #auth = inject(AuthService);

  // Wait for a definite browser auth state before loading per-user data or reporting 404.
  // SSR is explicitly anonymous; pending browser initialization remains undefined.
  readonly #authenticated = this.#auth.authenticated;

  readonly #identity = toSignal(this.#route.paramMap.pipe(map((route) => route.get('identity'))), {
    requireSync: true,
  });

  readonly #personID = toSignal(
    requireRouteParent(requireRouteParent(this.#route)).paramMap.pipe(map((params) => params.get('id') ?? '')),
    {
      requireSync: true,
    },
  );

  protected readonly picturesRouterLink = computed(() => ['/persons', this.#personID(), 'author']);

  protected readonly galleryRouterLink = computed(() => [
    '/persons',
    this.#personID(),
    'author',
    'gallery',
    this.#identity() ?? '',
  ]);

  protected readonly pictureResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `persons-person-author-picture-${this.#personID()}-${this.#identity() ?? ''}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      if (this.#authenticated() === undefined) return undefined;
      return {authenticated: !!this.#authenticated(), identity: this.#identity(), itemID: this.#personID()};
    },
    stream: ({params: {identity, itemID}}) => {
      if (!identity) {
        return notFoundError();
      }

      return this.#picturesApi.getPicture(
        picturePageRequest(this.#languageService.language, identity, {
          order: PicturesRequest.Order.ORDER_LIKES,
          pictureItem: PictureItemListOptions.create({
            itemId: itemID,
            typeId: PictureItemType.PICTURE_ITEM_AUTHOR,
          }),
        }),
      );
    },
  });

  protected readonly CommentsType = CommentsType;

  protected readonly errorMessage = errorMessage;

  constructor() {
    bindPicturePage(this.pictureResource, () => PageId.PICTURES);
  }

  protected reloadPicture() {
    this.pictureResource.reload();
  }
}
