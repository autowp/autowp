import type {BrandVehicleType} from '@grpc/spec.pb';
import type {RouteParam} from '@utils/route-param';
import type {Observable} from 'rxjs';

import {ChangeDetectionStrategy, Component, computed, effect, inject, input} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {GetBrandVehicleTypesRequest} from '@grpc/spec.pb';
import {ItemsClient} from '@grpc/spec.pbsc';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {CatalogueItemCard} from '@utils/list-item/catalogue-item-card';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {getVehicleTypeTranslation} from '@utils/translations';
import {errorMessage} from 'app/grpc';
import {map} from 'rxjs';

import {Paginator} from '../../paginator/paginator/paginator';
import {createCatalogueBrand} from '../catalogue-brand';
import {createCatalogueList} from '../catalogue-list';

@Component({
  selector: 'app-catalogue-cars',
  imports: [RouterLink, Paginator, CatalogueItemCard, ResourceStatus],
  templateUrl: './catalogue-cars.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CatalogueCars {
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #route = inject(ActivatedRoute);
  readonly #itemsClient = inject(ItemsClient);
  readonly #brand = createCatalogueBrand('cars');
  protected readonly brandResource = this.#brand.brandResource;
  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });
  protected readonly vehicleTypeCatname = toSignal(
    this.#route.paramMap.pipe(map((params) => params.get('vehicle_type'))),
    {requireSync: true},
  );
  protected readonly vehicleTypesResource = rxResource({
    id: `catalogue-cars-vehicle-types-${this.#brand.catname() ?? ''}`,
    params: () => this.#brand.brandData(),
    stream: ({params: brand}): Observable<BrandVehicleType[]> =>
      this.#itemsClient
        .getBrandVehicleTypes(new GetBrandVehicleTypesRequest({brandId: +brand.id}))
        .pipe(map((response) => response.items ?? [])),
  });

  protected readonly vehicleTypesData = computed(() =>
    this.vehicleTypesResource.hasValue() ? this.vehicleTypesResource.value() : undefined,
  );

  protected readonly currentVehicleType = computed(() =>
    this.vehicleTypesData()?.find((type) => type.catname === this.vehicleTypeCatname()),
  );

  protected readonly title = computed<string | undefined>(() => {
    const brand = this.#brand.brandData();
    if (!brand) {
      return undefined;
    }

    const currentVehicleType = this.currentVehicleType();
    const itemName =
      brand.nameOnly + (currentVehicleType ? ' ' + getVehicleTypeTranslation(currentVehicleType.name) : '');

    return $localize`${itemName} in chronological order`;
  });

  protected readonly vehicleTypeOptions = computed(() => {
    const brand = this.#brand.brandData();
    if (!brand) {
      return [];
    }

    const current = this.currentVehicleType();

    return (this.vehicleTypesData() ?? []).map((type) => ({
      active: type.id === current?.id,
      id: type.id,
      itemsCount: type.itemsCount,
      name: getVehicleTypeTranslation(type.name),
      route: ['/', brand.catname, 'cars', type.catname],
    }));
  });
  protected readonly resultResource = createCatalogueList(this.#brand, this.page, {
    catname: this.vehicleTypeCatname,
    current: this.currentVehicleType,
  });
  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (this.vehicleTypeCatname() && this.vehicleTypesResource.hasValue() && !this.currentVehicleType()) {
        this.#notFound.report();
      }
    });

    effect(() => {
      const title = this.title();
      if (title === undefined) {
        return;
      }

      this.#pageEnv.set({
        pageId: this.currentVehicleType() ? PageId.CATALOGUE_CARS_VEHICLE_TYPE : PageId.CATALOGUE_CARS,
        title,
      });
    });
  }
}
