import type {Picture} from '@grpc/spec.pb';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {CommentsType, PictureItemListOptions, PictureItemType, PicturesRequest} from '@grpc/spec.pb';
import {PicturesClient} from '@grpc/spec.pbsc';
import {AuthService} from '@services/auth-service';
import {LanguageService} from '@services/language';
import {createCatalogueBrand} from 'app/catalogue/catalogue-brand';
import {Comments} from 'app/comments/comments/comments';
import {errorMessage, notFoundError} from 'app/grpc';
import {PictureDetails} from 'app/picture/picture-details';
import {bindPicturePage, picturePageRequest} from 'app/picture/picture-page-support';
import {map} from 'rxjs';

import type {BrandPerspectivePageData} from '../../catalogue.module';
@Component({
  selector: 'app-catalogue-mixed-picture',
  imports: [RouterLink, Comments, PictureDetails],
  templateUrl: './catalogue-mixed-picture.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueMixedPicture {
  readonly #route = inject(ActivatedRoute);
  readonly #picturesClient = inject(PicturesClient);
  readonly #languageService = inject(LanguageService);
  readonly #auth = inject(AuthService);

  // Wait for a definite browser auth state before loading per-user data or reporting 404.
  // SSR is explicitly anonymous; pending browser initialization remains undefined.
  readonly #authenticated = this.#auth.authenticated;

  protected readonly CommentsType = CommentsType;

  protected readonly identity = toSignal(this.#route.paramMap.pipe(map((route) => route.get('identity'))), {
    requireSync: true,
  });

  // Static per-route config (mixed/other/logotypes each declare their own `data`), not a resolver
  // that changes without a fresh component instance, so requireSync is safe here.
  protected readonly data = toSignal(this.#route.data as Observable<BrandPerspectivePageData>, {requireSync: true});

  readonly #brand = createCatalogueBrand('mixed-picture', this.data().catname, this.identity);
  protected readonly brandResource = this.#brand.brandResource;
  protected readonly brandData = this.#brand.brandData;

  // Only fetches once brandResource has resolved - while it's still loading or in an error state,
  // this stays idle so the picture is never fetched (and never briefly flashed) under the wrong
  // brand.
  // #authenticated is folded into id and params: the picture carries per-user fields (subscribed,
  // the caller's own vote). A server-side render is anonymous; without this the client would keep
  // that anonymous snapshot after auth resolves. See CatalogueIndex.
  protected readonly pictureResource = rxResource({
    id: `catalogue-mixed-picture-${this.data().catname}-${this.#brand.catname() ?? ''}-${this.identity() ?? ''}${this.#authenticated() ? '-auth' : ''}`,
    params: () => {
      if (this.#authenticated() === undefined) return undefined;
      const brand = this.brandData();
      return brand ? {authenticated: !!this.#authenticated(), brand} : undefined;
    },
    stream: ({params: {brand}}): Observable<Picture> => {
      const identity = this.identity();
      if (!identity) {
        return notFoundError();
      }

      const data = this.data();

      return this.#picturesClient.getPicture(
        picturePageRequest(this.#languageService.language, identity, {
          order: PicturesRequest.Order.ORDER_RESOLUTION_DESC,
          pictureItem: new PictureItemListOptions({
            excludePerspectiveId: data.perspective_exclude_id ?? [],
            itemId: brand.id,
            perspectiveId: data.perspective_id,
            typeId: PictureItemType.PICTURE_ITEM_CONTENT,
          }),
        }),
      );
    },
  });

  protected readonly errorMessage = errorMessage;

  constructor() {
    bindPicturePage(this.pictureResource, () => this.data().picture_page.id);
  }

  protected reloadPicture() {
    this.pictureResource.reload();
  }
}
