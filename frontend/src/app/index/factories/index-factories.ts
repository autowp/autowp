import type {TopFactoriesList} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {RouterLink} from '@angular/router';
import {LanguageService} from '@services/language';
import {publicApiResource} from '@services/public-api-resource';
import {ResourceStatus} from '@utils/resource-status/resource-status';

import {IndexFactoriesFactory} from './factory/index-factories-factory';

@Component({
  selector: 'app-index-factories',
  imports: [ResourceStatus, RouterLink, IndexFactoriesFactory],
  templateUrl: './index-factories.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class IndexFactories {
  readonly #languageService = inject(LanguageService);

  protected readonly factoriesResource = publicApiResource<TopFactoriesList.AsProtobufJSON>(() => ({
    url: 'factories/top',
    params: {language: this.#languageService.language},
  }));
}
