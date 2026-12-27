import type {OnInit} from '@angular/core';

import {ChangeDetectionStrategy, Component, inject, linkedSignal} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {ItemFields, ItemListOptions, ItemsRequest, ItemType} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {ItemParentsApi} from '@services/item-parents-api';
import {LanguageService} from '@services/language';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {pageNumber} from '@utils/route-param';
import {map} from 'rxjs';

import {chunk} from '../../../chunk';
import {Paginator} from '../../../paginator/paginator/paginator';
import {positiveParam} from '../vod-params';
import {DonateVodSelectItem} from './item/donate-vod-select-item';
import {loadVehicles} from './vehicles';

@Component({
  selector: 'app-donate-vod-select',
  imports: [RouterLink, DonateVodSelectItem, Paginator, ResourceStatus],
  templateUrl: './donate-vod-select.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DonateVodSelect implements OnInit {
  readonly #route = inject(ActivatedRoute);
  readonly #pageEnv = inject(PageEnvService);
  readonly #parentsApi = inject(ItemParentsApi);
  readonly #itemsClient = inject(ItemsClient);
  readonly #language = inject(LanguageService).language;

  protected readonly brandID = toSignal(
    this.#route.queryParamMap.pipe(map((params) => positiveParam(params, 'brand_id'))),
  );
  readonly #page = toSignal(this.#route.queryParamMap.pipe(map((params) => pageNumber(params.getAll('page')))), {
    initialValue: 1,
  });

  protected readonly conceptsExpanded = linkedSignal({source: this.brandID, computation: () => false});

  protected readonly brandsResource = rxResource({
    id: 'donate-vod-brands-' + this.#page().toString(),
    params: () => (this.brandID() ? undefined : this.#page()),
    stream: ({params: page}) =>
      this.#itemsClient
        .list(
          new ItemsRequest({
            fields: new ItemFields({nameOnly: true}),
            language: this.#language,
            limit: 500,
            options: new ItemListOptions({typeId: ItemType.ITEM_TYPE_BRAND}),
            page,
          }),
        )
        .pipe(map((response) => ({columns: chunk(response.items ?? [], 6), paginator: response.paginator}))),
  });

  protected readonly vehiclesResource = rxResource({
    id: 'donate-vod-vehicles-' + (this.brandID() ?? ''),
    params: () => this.brandID(),
    stream: ({params}) =>
      loadVehicles(this.#parentsApi, this.#language, params, ItemType.ITEM_TYPE_BRAND).pipe(
        map((items) => ({
          vehicles: items.filter((row) => !row.item?.isConcept),
          concepts: items.filter((row) => row.item?.isConcept),
        })),
      ),
  });

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.DONATE});
  }
}
