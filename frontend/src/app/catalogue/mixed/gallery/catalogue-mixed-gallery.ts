import type {Picture} from '@grpc/spec.pb';
import type {RouteParam} from '@utils/route-param';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute} from '@angular/router';
import {PictureItemType, PicturesRequest} from '@grpc/spec.pb';
import {PageEnvService} from '@services/page-env.service';
import {errorMessage} from 'app/api-error';
import {createCatalogueBrand} from 'app/catalogue/catalogue-brand';

import type {BrandPerspectivePageData} from '../../catalogue.module';

import {Gallery} from '../../../gallery/gallery';

@Component({
  selector: 'app-catalogue-mixed-gallery',
  imports: [Gallery],
  templateUrl: './catalogue-mixed-gallery.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueMixedGallery {
  readonly #pageEnv = inject(PageEnvService);
  readonly #route = inject(ActivatedRoute);

  readonly identity = input<null | string, RouteParam>(null, {
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? null,
  });

  // Static per-route config (mixed/other/logotypes each declare their own `data`), not a resolver
  // that changes without a fresh component instance, so requireSync is safe here.
  protected readonly data = toSignal(this.#route.data as Observable<BrandPerspectivePageData>, {requireSync: true});

  readonly #brand = createCatalogueBrand('mixed-gallery', this.data().catname);
  protected readonly brandResource = this.#brand.brandResource;

  protected readonly order = PicturesRequest.Order.ORDER_RESOLUTION_DESC;
  protected readonly contentType = PictureItemType.PICTURE_ITEM_CONTENT;
  protected readonly errorMessage = errorMessage;

  protected pictureSelected(item: null | Picture) {
    if (item) {
      this.#pageEnv.set({
        layout: {isGalleryPage: true},
        pageId: this.data().picture_page.id,
        title: item.nameText,
      });
    }
  }
}
