import type {Item} from '@grpc/spec.pb';
import type {InvalidParams} from '@utils/invalid-params.pipe';

import {ChangeDetectionStrategy, Component, computed, inject, input, output, signal} from '@angular/core';
import {ItemType, UpdateItemRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {NgbProgressbar} from '@ng-bootstrap/ng-bootstrap';
import {GrpcStatusEvent} from '@ngx-grpc/common';
import {FieldMask} from '@ngx-grpc/well-known-types';
import {AuthService, Role} from '@services/auth-service';
import {CatalogueDetailsApi} from '@services/catalogue-details-api';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {firstValueFrom} from 'rxjs';

import type {ItemMetaFormResult} from '../../item-meta-form/item-meta-form';

import {extractFieldViolations, fieldViolations2InvalidParams} from '../../../../grpc';
import {ToastsService} from '../../../../toasts/toasts.service';
import {ItemMetaForm, itemMetaFormResultsToAPIItem} from '../../item-meta-form/item-meta-form';
@Component({
  selector: 'app-moder-items-item-meta',
  imports: [NgbProgressbar, ItemMetaForm, ResourceStatus],
  templateUrl: './moder-items-item-meta.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemMeta {
  readonly #auth = inject(AuthService);

  readonly #catalogue = inject(CatalogueDetailsApi);
  readonly #itemsClient = inject(ItemsClient);
  readonly #toastService = inject(ToastsService);
  readonly saved = output();
  readonly item = input.required<Item>();

  protected readonly loadingNumber = signal(false);

  protected readonly canEditMeta = this.#auth.hasRole(Role.CARS_MODER);
  protected readonly invalidParams = signal<InvalidParams>({});

  readonly #vehicleTypesItemId = computed(() => {
    if (!this.canEditMeta()) return undefined;
    const item = this.item();
    return [ItemType.ITEM_TYPE_TWINS, ItemType.ITEM_TYPE_VEHICLE].includes(item.itemTypeId) ? item.id : undefined;
  });
  protected readonly vehicleTypesResource = this.#catalogue.vehicleTypesResource(this.#vehicleTypesItemId);
  protected readonly vehicleTypeIDs = computed(() => {
    if (!this.#vehicleTypesItemId()) return [];
    if (!this.vehicleTypesResource.hasValue()) return undefined;
    return (this.vehicleTypesResource.value().items ?? []).map((row) => row.vehicleTypeId);
  });

  protected async saveMeta(item: Item, event: ItemMetaFormResult) {
    const originalIds = this.vehicleTypeIDs();
    if (this.loadingNumber() || !originalIds) return;
    const newItem = itemMetaFormResultsToAPIItem(event);
    newItem.id = item.id;

    const mask = ['name'];

    switch (item.itemTypeId) {
      case ItemType.ITEM_TYPE_BRAND:
        mask.push('begin_year', 'end_year', 'begin_month', 'end_month', 'today', 'full_name', 'catname');
        break;
      case ItemType.ITEM_TYPE_CATEGORY:
        mask.push('begin_year', 'end_year', 'begin_month', 'end_month', 'today', 'catname');
        break;
      case ItemType.ITEM_TYPE_COPYRIGHT:
        break;
      case ItemType.ITEM_TYPE_ENGINE:
      case ItemType.ITEM_TYPE_VEHICLE:
        mask.push(
          'begin_year',
          'end_year',
          'begin_month',
          'end_month',
          'today',
          'spec_id',
          'spec_inherit',
          'is_concept',
          'is_concept_inherit',
          'produced',
          'produced_exactly',
          'body',
          'begin_model_year',
          'end_model_year',
          'begin_model_year_fraction',
          'end_model_year_fraction',
          'is_group',
        );
        break;
      case ItemType.ITEM_TYPE_FACTORY:
      case ItemType.ITEM_TYPE_MUSEUM:
        mask.push('begin_year', 'end_year', 'begin_month', 'end_month', 'today', 'location');
        break;
      case ItemType.ITEM_TYPE_PERSON:
        mask.push('begin_year', 'end_year', 'begin_month', 'end_month', 'today');
        break;
      case ItemType.ITEM_TYPE_TWINS:
        mask.push('begin_year', 'end_year', 'begin_month', 'end_month', 'today');
        break;
    }

    const paths = mask.filter((path) => {
      const key = path.replaceAll(/_([a-z])/gu, (_, letter: string) => letter.toUpperCase()) as keyof Item.AsObject;
      if (key === 'specId' && item.specInherit && newItem.specInherit) return false;
      if (key === 'isConcept' && item.isConceptInherit && newItem.isConceptInherit) return false;
      return JSON.stringify(item[key]) !== JSON.stringify(newItem[key]);
    });
    const typesChanged =
      originalIds.length !== event.vehicle_type_id.length ||
      originalIds.some((id) => !event.vehicle_type_id.includes(id));
    if (typesChanged) {
      paths.push('vehicle_type_ids');
      newItem.vehicleTypeIds = event.vehicle_type_id;
    }
    this.invalidParams.set({});
    if (!paths.length) return;
    this.loadingNumber.set(true);
    try {
      await firstValueFrom(
        this.#itemsClient.updateItem(
          new UpdateItemRequest({
            item: newItem,
            previousVehicleTypeIds: typesChanged ? originalIds : [],
            updateMask: new FieldMask({paths}),
          }),
        ),
      );
      if (this.item() === item) this.saved.emit();
    } catch (error: unknown) {
      if (this.item() !== item) return;
      const issues = error instanceof GrpcStatusEvent ? extractFieldViolations(error) : [];
      this.invalidParams.set(fieldViolations2InvalidParams(issues));
      if (!issues.length) this.#toastService.handleError(error);
    } finally {
      this.loadingNumber.set(false);
    }
  }
}
