import {ChangeDetectionStrategy, Component, computed, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {CommentsType, ItemType} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {PageId} from '@services/page-id';
import {requireRouteParent} from '@utils/require-route-parent';
import {errorMessage, notFoundError} from 'app/grpc';
import {bindPicturePage, itemContentPictures, picturePageRequest} from 'app/picture/picture-page-support';
import {map, of, switchMap} from 'rxjs';

import {Comments} from '../../../comments/comments/comments';
import {PictureDetails} from '../../../picture/picture-details';
import {CategoriesService} from '../../service';
@Component({
  selector: 'app-category-picture',
  imports: [Comments, PictureDetails],
  templateUrl: './category-picture.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CategoryPicture {
  readonly #route = inject(ActivatedRoute);
  readonly #categoriesService = inject(CategoriesService);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);
  readonly #auth = inject(AuthService);

  // Wait for a definite browser auth state before loading per-user data or reporting 404.
  // SSR is explicitly anonymous; pending browser initialization remains undefined.
  readonly #authenticated = this.#auth.authenticated;

  readonly #identity = toSignal(this.#route.paramMap.pipe(map((route) => route.get('identity'))), {
    requireSync: true,
  });

  // No params function: categoryPipe$'s Observable is itself long-lived and already reacts to
  // route param changes internally (see CategoriesService.categoryPipe$).
  protected readonly categoryDataResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: 'category-picture-category-data',
    stream: () =>
      this.#categoriesService
        .categoryPipe$(requireRouteParent(requireRouteParent(this.#route)))
        .pipe(switchMap((data) => (data.current ? of(data) : notFoundError()))),
  });

  // resource.value() throws while its resource is in an error state - hasValue() is the reactive
  // guard against that; this resource's error has no dedicated slot in the template (only
  // pictureResource's is shown), so every consumer below just degrades to its "no data yet"
  // branch (same as while still loading).
  protected readonly categoryData = computed(() =>
    this.categoryDataResource.hasValue() ? this.categoryDataResource.value() : undefined,
  );

  protected readonly currentRouterLinkPrefix = computed(() => {
    const data = this.categoryData();
    if (!data?.category) {
      return null;
    }

    if (data.current?.itemTypeId === ItemType.ITEM_TYPE_CATEGORY) {
      return ['/category', data.current.catname, 'pictures'];
    }

    return ['/category', data.category.catname, ...data.pathCatnames, 'pictures'];
  });

  protected readonly currentRouterLinkGallery = computed(() => {
    const data = this.categoryData();
    const identity = this.#identity();
    if (!data?.category || !identity) {
      return null;
    }

    if (data.current?.itemTypeId === ItemType.ITEM_TYPE_CATEGORY) {
      return ['/category', data.current.catname, 'gallery', identity];
    }

    return ['/category', data.category.catname, ...data.pathCatnames, 'gallery', identity];
  });

  // #authenticated is folded into id and params: the picture carries per-user fields (subscribed,
  // the caller's own vote). A server-side render is anonymous; without this the client would keep
  // that anonymous snapshot after auth resolves. See CatalogueIndex.
  protected readonly pictureResource = rxResource({
    id: `category-picture-${this.#identity() ?? ''}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      if (this.#authenticated() === undefined) return undefined;
      const current = this.categoryData()?.current;

      return current ? {authenticated: !!this.#authenticated(), current, identity: this.#identity()} : undefined;
    },
    stream: ({params: {current, identity}}) => {
      if (!identity) {
        return notFoundError();
      }

      return this.#picturesClient.getPicture(
        picturePageRequest(this.#languageService.language, identity, itemContentPictures(current.id)),
      );
    },
  });

  protected readonly CommentsType = CommentsType;

  protected readonly errorMessage = errorMessage;

  constructor() {
    bindPicturePage(this.pictureResource, () => PageId.PICTURE, this.categoryDataResource.error);
  }

  protected reloadPicture() {
    this.pictureResource.reload();
  }
}
