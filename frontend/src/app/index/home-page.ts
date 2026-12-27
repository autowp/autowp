import type {OnInit} from '@angular/core';
import type {TopPersonsList} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, computed, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {ItemOfDayRequest, PictureItemType} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {skipAuthMetadata} from '@services/api.service';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {publicApiResource} from '@services/public-api-resource';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {RemarkModule} from 'ngx-remark';

import {ItemOfDayCard} from '../item-of-day/item-of-day/item-of-day-card';
import {IndexBrands} from './brands/index-brands';
import {IndexCategories} from './categories/index-categories';
import {IndexDonate} from './donate/index-donate';
import {IndexFactories} from './factories/index-factories';
import {IndexPictures} from './pictures/index-pictures';
import {IndexSpecsCars} from './specs-cars/index-specs-cars';
import {IndexTwins} from './twins/index-twins';

@Component({
  selector: 'app-index',
  imports: [
    ResourceStatus,
    ItemOfDayCard,
    IndexDonate,
    IndexBrands,
    IndexPictures,
    IndexTwins,
    IndexCategories,
    RouterLink,
    IndexFactories,
    IndexSpecsCars,
    RemarkModule,
  ],
  templateUrl: './home-page.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class HomePage implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);
  readonly #userService = inject(UserService);

  protected readonly mosts = [
    {
      name: $localize`Most fastest roadsters`,
      route: '/mosts/fastest/roadster',
    },
    {
      name: $localize`Most mighty sedans today`,
      route: '/mosts/mighty/sedan/today',
    },
    {
      name: $localize`Most dynamic universals in 2000's`,
      route: '/mosts/dynamic/universal/2000-09',
    },
    {
      name: $localize`Most heavy trucks`,
      route: '/mosts/heavy/truck',
    },
  ];

  protected readonly itemOfDayResource = rxResource({
    id: 'index-item-of-day',
    stream: () =>
      this.#itemsClient.getItemOfDay(
        new ItemOfDayRequest({language: this.#languageService.language}),
        skipAuthMetadata(),
      ),
  });

  protected readonly itemOfDay = computed(() =>
    this.itemOfDayResource.hasValue() ? this.itemOfDayResource.value() : undefined,
  );
  protected readonly userResource = rxResource({
    id: 'index-item-of-day-user',
    params: () => this.itemOfDay()?.userId,
    stream: ({params}) => this.#userService.getUser$(params),
  });

  protected readonly contentPersonsResource = publicApiResource<TopPersonsList.AsProtobufJSON>(() => ({
    url: 'persons/top',
    params: {language: this.#languageService.language, pictureItemType: PictureItemType.PICTURE_ITEM_CONTENT},
  }));
  protected readonly authorPersonsResource = publicApiResource<TopPersonsList.AsProtobufJSON>(() => ({
    url: 'persons/top',
    params: {language: this.#languageService.language, pictureItemType: PictureItemType.PICTURE_ITEM_AUTHOR},
  }));

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.HOME});
  }
}
