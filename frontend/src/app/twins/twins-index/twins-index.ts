import type {OnInit} from '@angular/core';
import type {TwinsBrandsList, TwinsBrandsListItem} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {RouterLink} from '@angular/router';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {publicApiResource} from '@services/public-api-resource';
import {ResourceStatus} from '@utils/resource-status/resource-status';

import {brandIcons} from '../../brands/brand-icons';

@Component({
  selector: 'app-twins-index',
  imports: [ResourceStatus, RouterLink],
  templateUrl: './twins-index.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class TwinsIndex implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  readonly #languageService = inject(LanguageService);

  protected readonly brandsResource = publicApiResource<TwinsBrandsList.AsProtobufJSON>(() => ({
    url: 'twins/brands',
    params: {language: this.#languageService.language},
  }));

  protected readonly iconsData = brandIcons();

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.TWINS});
  }

  protected cssClass(item: TwinsBrandsListItem.AsProtobufJSON): string {
    return item.catname.replaceAll('.', '_');
  }
}
