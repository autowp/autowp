import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemsRequest,
  ItemType,
  PictureFields,
  PictureItemListOptions,
  PictureListOptions,
  PicturesRequest,
  PictureStatus,
} from '@grpc/models';
import {authenticatedParams, AuthService} from '@services/auth-service';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {PicturesApi} from '@services/pictures-api';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {isNotFoundError, notFoundError} from 'app/api-error';
import {map, of, switchMap} from 'rxjs';

import {Paginator} from '../../../../paginator/paginator/paginator';
import {Thumbnail} from '../../../../thumbnail/thumbnail/thumbnail';

@Component({
  selector: 'app-users-user-pictures-brand',
  imports: [ResourceStatus, RouterLink, Paginator, Thumbnail],
  templateUrl: './users-user-pictures-brand.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UsersUserPicturesBrand {
  readonly #authenticated = inject(AuthService).authenticated;
  readonly #userService = inject(UserService);
  readonly #notFound = inject(NotFoundService);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsApi = inject(ItemsApi);
  readonly #picturesApi = inject(PicturesApi);
  readonly #languageService = inject(LanguageService);

  readonly #identity = toSignal(this.#route.paramMap.pipe(map((params) => params.get('identity') ?? '')), {
    requireSync: true,
  });

  readonly #catname = toSignal(this.#route.paramMap.pipe(map((params) => params.get('brand') ?? '')), {
    requireSync: true,
  });

  readonly page = input<number, RouteParam>(1, {transform: pageNumber});

  protected readonly userResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `users-user-pictures-brand-user-${this.#identity()}`,
    params: () => this.#identity(),
    stream: ({params: identity}) =>
      identity
        ? this.#userService
            .getByIdentity$(identity, undefined)
            .pipe(switchMap((user) => (user && !user.deleted ? of(user) : notFoundError())))
        : notFoundError(),
  });

  protected readonly brandResource = rxResource({
    id: `users-user-pictures-brand-${this.#catname()}`,
    params: () => this.#catname(),
    stream: ({params: catname}) =>
      this.#itemsApi
        .list(
          ItemsRequest.create({
            fields: ItemFields.create({
              nameOnly: true,
            }),
            language: this.#languageService.language,
            limit: 1,
            options: ItemListOptions.create({
              catname,
              typeId: ItemType.ITEM_TYPE_BRAND,
            }),
          }),
        )
        .pipe(switchMap((response) => (response.items.length ? of(response.items[0]) : notFoundError()))),
  });

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that, so downstream consumers below don't blow up on a non-NOT_FOUND
  // userResource/brandResource error (surfaced generically by the template instead).
  protected readonly userData = computed(() => (this.userResource.hasValue() ? this.userResource.value() : undefined));
  protected readonly brandData = computed(() =>
    this.brandResource.hasValue() ? this.brandResource.value() : undefined,
  );

  protected readonly title = computed(() => {
    const brand = this.brandData();

    return brand ? $localize`${brand.nameOnly} pictures` : null;
  });

  protected readonly dataResource = rxResource({
    id: `users-user-pictures-brand-data-${this.#identity()}-${this.#catname()}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      const user = this.userData();
      const brand = this.brandData();

      return user && brand
        ? authenticatedParams(this.#authenticated(), {brandId: brand.id, page: this.page(), userId: user.id})
        : undefined;
    },
    stream: ({params: {brandId, page, userId}}) =>
      this.#picturesApi.getPictures(
        PicturesRequest.create({
          fields: PictureFields.create({
            commentsCount: true,
            moderVote: true,
            nameHtml: true,
            nameText: true,
            thumbMedium: true,
            views: true,
            votes: true,
          }),
          language: this.#languageService.language,
          limit: 30,
          options: PictureListOptions.create({
            ownerId: userId,
            pictureItem: PictureItemListOptions.create({
              itemParentCacheAncestor: ItemParentCacheListOptions.create({parentId: brandId}),
            }),
            status: PictureStatus.PICTURE_STATUS_ACCEPTED,
          }),
          order: PicturesRequest.Order.ORDER_CREATED_AT_DESC,
          page,
          paginator: true,
        }),
      ),
  });

  constructor() {
    effect(() => {
      if (isNotFoundError(this.userResource.error()) || isNotFoundError(this.brandResource.error())) {
        this.#notFound.report();
        return;
      }

      const brand = this.brandData();
      if (brand) {
        this.#pageEnv.set({
          pageId: PageId.USER_PICTURES_BRAND,
          title: $localize`${brand.nameOnly} pictures`,
        });
      }
    });
  }
}
