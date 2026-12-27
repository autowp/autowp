import type {Item} from '@grpc/spec.pb';
import type {InvalidParams} from '@utils/invalid-params.pipe';

import {HttpErrorResponse} from '@angular/common/http';
import {ChangeDetectionStrategy, Component, computed, inject, input, output, signal} from '@angular/core';
import {ItemType} from '@grpc/spec.pb';
import {NgbProgressbar} from '@ng-bootstrap/ng-bootstrap';
import {AuthService, Role} from '@services/auth-service';
import {CatalogueDetailsApi} from '@services/catalogue-details-api';
import {jsonFieldViolations} from '@utils/json-field-violations';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {firstValueFrom} from 'rxjs';

import type {ItemMetaFormResult} from '../../item-meta-form/item-meta-form';

import {ToastsService} from '../../../../toasts/toasts.service';
import {itemMetadata, ItemMetaForm} from '../../item-meta-form/item-meta-form';
@Component({
  selector: 'app-moder-items-item-meta',
  imports: [NgbProgressbar, ItemMetaForm, ResourceStatus],
  templateUrl: './moder-items-item-meta.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerItemsItemMeta {
  readonly #auth = inject(AuthService);

  readonly #catalogue = inject(CatalogueDetailsApi);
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
    const newItem = itemMetadata(event);

    const fields: (keyof typeof newItem)[] = ['name'];

    switch (item.itemTypeId) {
      case ItemType.ITEM_TYPE_BRAND:
        fields.push('beginYear', 'endYear', 'beginMonth', 'endMonth', 'today', 'fullName', 'catname');
        break;
      case ItemType.ITEM_TYPE_CATEGORY:
        fields.push('beginYear', 'endYear', 'beginMonth', 'endMonth', 'today', 'catname');
        break;
      case ItemType.ITEM_TYPE_COPYRIGHT:
        break;
      case ItemType.ITEM_TYPE_ENGINE:
      case ItemType.ITEM_TYPE_VEHICLE:
        fields.push(
          'beginYear',
          'endYear',
          'beginMonth',
          'endMonth',
          'today',
          'specId',
          'specInherit',
          'isConcept',
          'isConceptInherit',
          'produced',
          'producedExactly',
          'body',
          'beginModelYear',
          'endModelYear',
          'beginModelYearFraction',
          'endModelYearFraction',
          'isGroup',
        );
        break;
      case ItemType.ITEM_TYPE_FACTORY:
      case ItemType.ITEM_TYPE_MUSEUM:
        fields.push('beginYear', 'endYear', 'beginMonth', 'endMonth', 'today', 'location');
        break;
      case ItemType.ITEM_TYPE_PERSON:
        fields.push('beginYear', 'endYear', 'beginMonth', 'endMonth', 'today');
        break;
      case ItemType.ITEM_TYPE_TWINS:
        fields.push('beginYear', 'endYear', 'beginMonth', 'endMonth', 'today');
        break;
    }

    const changed = fields.filter((key) => {
      if (key === 'specId' && item.specInherit && newItem.specInherit) return false;
      if (key === 'isConcept' && item.isConceptInherit && newItem.isConceptInherit) return false;
      if (key === 'location')
        return (
          item.location?.latitude !== newItem.location?.latitude ||
          item.location?.longitude !== newItem.location?.longitude
        );
      if (key === 'today' || key === 'produced') return (item[key]?.value ?? null) !== newItem[key];
      return item[key] !== newItem[key];
    });
    const typesChanged =
      originalIds.length !== event.vehicle_type_id.length ||
      originalIds.some((id) => !event.vehicle_type_id.includes(id));
    this.invalidParams.set({});
    if (!changed.length && !typesChanged) return;
    const patch = {
      ...Object.fromEntries(changed.map((key) => [key, newItem[key]])),
      ...(typesChanged ? {vehicleTypeIds: event.vehicle_type_id} : {}),
    };
    this.loadingNumber.set(true);
    try {
      await firstValueFrom(this.#catalogue.updateItem(item.id, patch, typesChanged ? originalIds : []));
      if (this.item() === item) this.saved.emit();
    } catch (error: unknown) {
      if (this.item() !== item) return;
      const issues = error instanceof HttpErrorResponse ? jsonFieldViolations(error.error) : {};
      this.invalidParams.set(issues);
      if (!Object.keys(issues).length) this.#toastService.handleError(error);
    } finally {
      this.loadingNumber.set(false);
    }
  }
}
