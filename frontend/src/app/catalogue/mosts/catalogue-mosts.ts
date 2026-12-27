import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, effect, inject, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {errorMessage} from 'app/api-error';
import {createCatalogueBrand} from 'app/catalogue/catalogue-brand';
import {MostsContents} from 'app/mosts/contents/mosts-contents';

@Component({
  selector: 'app-catalogue-mosts',
  imports: [RouterLink, MostsContents],
  templateUrl: './catalogue-mosts.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueMosts {
  readonly #pageEnv = inject(PageEnvService);

  readonly ratingCatname = input<null | string, RouteParam>(null, {
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? null,
  });
  readonly typeCatname = input<null | string, RouteParam>(null, {
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? null,
  });
  readonly yearsCatname = input<null | string, RouteParam>(null, {
    transform: (value: RouteParam) => (Array.isArray(value) ? value[0] : value) ?? null,
  });

  readonly #brand = createCatalogueBrand('mosts');
  protected readonly brandResource = this.#brand.brandResource;
  protected readonly brandData = this.#brand.brandData;

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      const brand = this.brandData();
      if (brand) {
        // pageId 21 is the mosts page - matching MostsContents's own effect, which runs
        // after this one (it's a child component) and would otherwise leave the two disagreeing.
        // That child sets no title, so the title set here is the one that reaches the document.
        this.#pageEnv.set({
          pageId: PageId.MOSTS,
          title: $localize`${brand.nameText} Mostly`,
        });
      }
    });
  }
}
