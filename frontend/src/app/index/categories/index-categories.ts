import type {TopCategoriesList} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {RouterLink} from '@angular/router';
import {LanguageService} from '@services/language';
import {publicApiResource} from '@services/public-api-resource';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {RemarkModule} from 'ngx-remark';

import {IndexCategoriesCategory} from './category/index-categories-category';

@Component({
  selector: 'app-index-categories',
  imports: [ResourceStatus, RouterLink, IndexCategoriesCategory, RemarkModule],
  templateUrl: './index-categories.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class IndexCategories {
  readonly #languageService = inject(LanguageService);

  protected readonly resultResource = publicApiResource<TopCategoriesList.AsProtobufJSON>(() => ({
    url: 'categories/top',
    params: {language: this.#languageService.language},
  }));
}
