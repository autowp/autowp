import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {GetTopFactoriesListRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {ResourceStatus} from '@utils/resource-status/resource-status';

import {IndexFactoriesFactory} from './factory/index-factories-factory';

@Component({
  selector: 'app-index-factories',
  imports: [ResourceStatus, RouterLink, IndexFactoriesFactory],
  templateUrl: './index-factories.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class IndexFactories {
  readonly #items = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  protected readonly factoriesResource = rxResource({
    id: 'index-factories',
    stream: () =>
      this.#items.getTopFactoriesList(
        new GetTopFactoriesListRequest({
          language: this.#languageService.language,
        }),
      ),
  });
}
