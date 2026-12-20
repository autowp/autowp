import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input} from '@angular/core';
import {RouterLink} from '@angular/router';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {CatalogueItemCard} from '@utils/list-item/catalogue-item-card';
import {errorMessage} from 'app/grpc';

import {Paginator} from '../../paginator/paginator/paginator';
import {createCatalogueBrand} from '../catalogue-brand';
import {createCatalogueList} from '../catalogue-list';

@Component({
  selector: 'app-catalogue-concepts',
  imports: [RouterLink, Paginator, CatalogueItemCard],
  templateUrl: './catalogue-concepts.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueConcepts {
  readonly #pageEnv = inject(PageEnvService);
  readonly #brand = createCatalogueBrand('concepts');
  protected readonly brandResource = this.#brand.brandResource;
  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });
  protected readonly title = computed<string | undefined>(() => {
    const brand = this.#brand.brandData();
    return brand ? $localize`${brand.nameOnly} concepts & prototypes` : undefined;
  });

  protected readonly dataResource = createCatalogueList(this.#brand, this.page);
  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      const title = this.title();
      if (title === undefined) {
        return;
      }

      this.#pageEnv.set({
        pageId: PageId.CATALOGUE_CONCEPTS,
        title,
      });
    });
  }
}
