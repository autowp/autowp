import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {GetTopCategoriesListRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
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
  readonly #items = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  protected readonly resultResource = rxResource({
    id: 'index-categories',
    stream: () =>
      this.#items.getTopCategoriesList(
        new GetTopCategoriesListRequest({
          language: this.#languageService.language,
        }),
      ),
  });
}
