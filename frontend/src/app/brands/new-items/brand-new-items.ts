import type {NewItemsResponse} from '@grpc/spec.pb';

import {httpResource} from '@angular/common/http';
import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {API_ORIGIN} from '@services/api-origin';
import {LanguageService} from '@services/language';
import {ResourceStatus} from '@utils/resource-status/resource-status';

@Component({
  selector: 'app-brand-new-items',
  imports: [ResourceStatus],
  templateUrl: './brand-new-items.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class BrandNewItems {
  readonly #origin = inject(API_ORIGIN);
  readonly #languageService = inject(LanguageService);
  readonly brandId = input.required<string>();

  protected readonly responseResource = httpResource<NewItemsResponse.AsProtobufJSON>(() => ({
    url: this.#origin + '/api/v3/brands/' + encodeURIComponent(this.brandId()) + '/new-items',
    params: {language: this.#languageService.language},
    transferCache: false,
  }));
}
