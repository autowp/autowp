import type {OnInit} from '@angular/core';
import type {AlphaResponse} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {ItemFields, ItemListOptions, ItemsRequest, ItemType} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {JsonApi} from '@services/json-api';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {map} from 'rxjs';

import {Paginator} from '../../../paginator/paginator/paginator';

@Component({
  selector: 'app-moder-items-alpha',
  imports: [RouterLink, Paginator, ResourceStatus],
  templateUrl: './moder-items-alpha.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsAlpha implements OnInit {
  readonly #jsonApi = inject(JsonApi);
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #itemsClient = inject(ItemsClient);
  readonly #languageService = inject(LanguageService);

  protected readonly groups = rxResource({
    stream: () => this.#jsonApi.get<AlphaResponse.AsProtobufJSON>('catalogue/vehicle-initials'),
  });
  protected readonly query = toSignal(
    this.#route.queryParamMap.pipe(
      map((params) => ({char: params.get('char'), page: pageNumber(params.getAll('page'))})),
    ),
    {requireSync: true},
  );
  protected readonly items = rxResource({
    params: () => (this.query().char ? this.query() : undefined),
    stream: ({params}) =>
      this.#itemsClient.list(
        new ItemsRequest({
          fields: new ItemFields({nameHtml: true}),
          language: this.#languageService.language,
          limit: 40,
          options: new ItemListOptions({
            typeId: ItemType.ITEM_TYPE_VEHICLE,
            nameFirstChar: params.char ?? '',
            nameFirstCharAnyLanguage: true,
          }),
          page: params.page,
        }),
      ),
  });

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_ITEMS_ALPHA,
    });
  }
}
