import type {OnInit} from '@angular/core';
import type {TwinsBrandsListItem} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {GetTwinsBrandsListRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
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
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  protected readonly brandsResource = rxResource({
    id: 'twins-index-brands',
    stream: () =>
      this.#itemsClient.getTwinsBrandsList(new GetTwinsBrandsListRequest({language: this.#languageService.language})),
  });

  protected readonly iconsData = brandIcons();

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.TWINS});
  }

  protected cssClass(item: TwinsBrandsListItem): string {
    return item.catname.replaceAll('.', '_');
  }
}
