import type {TopBrandsList} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, inject} from '@angular/core';
import {RouterLink} from '@angular/router';
import {LanguageService} from '@services/language';
import {publicApiResource} from '@services/public-api-resource';
import {ResourceStatus} from '@utils/resource-status/resource-status';

import {IndexBrandsBrand} from './brand/index-brands-brand';

@Component({
  selector: 'app-index-brands',
  imports: [ResourceStatus, RouterLink, IndexBrandsBrand],
  templateUrl: './index-brands.html',
  styleUrl: './index-brands.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class IndexBrands {
  readonly #languageService = inject(LanguageService);

  // Deterministic (not truly random) so the skeleton's widths match between the SSR pass and
  // client hydration - Math.random() here would produce a different sequence each time and
  // mismatch the @for block's per-item tracking in the template.
  protected readonly placeholderItems = Array.from({length: 60}, (_, i) => ({width: 3 + (i % 6)}));

  protected readonly resultResource = publicApiResource<TopBrandsList.AsProtobufJSON>(() => ({
    url: 'brands/top',
    params: {language: this.#languageService.language},
  }));
  protected readonly result = computed(() => {
    if (!this.resultResource.hasValue()) return undefined;
    const {brands, total} = this.resultResource.value();
    return {brands, more: brands ? total - brands.length : 0};
  });
}
