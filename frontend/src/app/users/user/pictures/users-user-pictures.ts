import type {OnInit} from '@angular/core';
import type {Item} from '@grpc/models';

import {ChangeDetectionStrategy, Component, computed, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {
  ItemFields,
  ItemListOptions,
  ItemParentCacheListOptions,
  ItemsRequest,
  ItemType,
  PictureItemListOptions,
  PictureListOptions,
  PictureStatus,
} from '@grpc/models';
import {ItemsApi} from '@services/items-api';
import {LanguageService} from '@services/language';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {errorMessage, isNotFoundError, notFoundError} from 'app/api-error';
import {brandIcons} from 'app/brands/brand-icons';
import {map, of, switchMap} from 'rxjs';

@Component({
  selector: 'app-users-user-pictures',
  imports: [RouterLink],
  templateUrl: './users-user-pictures.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class UsersUserPictures implements OnInit {
  readonly #userService = inject(UserService);
  readonly #route = inject(ActivatedRoute);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsApi = inject(ItemsApi);
  readonly #languageService = inject(LanguageService);
  protected readonly iconsData = brandIcons();
  readonly #identity = toSignal(this.#route.paramMap.pipe(map((params) => params.get('identity') ?? '')), {
    requireSync: true,
  });

  protected readonly userResource = rxResource({
    id: `users-user-pictures-user-${this.#identity()}`,
    params: () => this.#identity(),
    stream: ({params: identity}) =>
      this.#userService
        .getByIdentity$(identity, undefined)
        .pipe(switchMap((user) => (user ? of(user) : notFoundError()))),
  });

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that.
  protected readonly user = computed(() => {
    if (!this.userResource.hasValue()) {
      return null;
    }

    const user = this.userResource.value();

    return {
      id: user.id,
      identity: user.identity || 'user' + user.id,
      name: user.name,
    };
  });

  protected readonly brandsResource = rxResource({
    id: `users-user-pictures-brands-${this.#identity()}`,
    params: () => this.user()?.id,
    stream: ({params: userId}) =>
      this.#itemsApi
        .list(
          ItemsRequest.create({
            fields: ItemFields.create({
              descendantPicturesCount: true,
              nameOnly: true,
            }),
            language: this.#languageService.language,
            options: ItemListOptions.create({
              descendant: ItemParentCacheListOptions.create({
                pictureItemsByItemId: PictureItemListOptions.create({
                  pictures: PictureListOptions.create({
                    ownerId: userId,
                    status: PictureStatus.PICTURE_STATUS_ACCEPTED,
                  }),
                }),
              }),
              typeId: ItemType.ITEM_TYPE_BRAND,
            }),
            order: ItemsRequest.Order.NAME_NAT,
          }),
        )
        .pipe(map((brands) => brands.items)),
  });

  // Same reasoning as userData/iconsData above - lets the template show brandsResource's error
  // inline instead of throwing while iterating.
  protected readonly brandsData = computed(() =>
    this.brandsResource.hasValue() ? this.brandsResource.value() : undefined,
  );

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (isNotFoundError(this.userResource.error())) {
        this.#notFound.report();
      }
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.USER_PICTURES});
  }

  protected cssClass(item: Item) {
    return item.catname.replaceAll('.', '_');
  }
}
