import type {TopTwinsBrandsList} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {RouterLink} from '@angular/router';
import {LanguageService} from '@services/language';
import {publicApiResource} from '@services/public-api-resource';
import {NameCount} from '@utils/name-count/name-count';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {RemarkModule} from 'ngx-remark';

@Component({
  selector: 'app-index-twins',
  imports: [ResourceStatus, RouterLink, RemarkModule, NameCount],
  templateUrl: './index-twins.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class IndexTwins {
  readonly #languageService = inject(LanguageService);

  protected readonly itemsResource = publicApiResource<TopTwinsBrandsList.AsProtobufJSON>(() => ({
    url: 'twins/brands/top',
    params: {language: this.#languageService.language},
  }));
}
