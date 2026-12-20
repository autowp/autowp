import {ChangeDetectionStrategy, Component, computed, input} from '@angular/core';
import {RouterLink} from '@angular/router';

import type {CatalogueData} from '../catalogue-service';

import {CatalogueService} from '../catalogue-service';

@Component({
  selector: 'app-vehicle-breadcrumbs',
  imports: [RouterLink],
  templateUrl: './vehicle-breadcrumbs.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class VehicleBreadcrumbs {
  readonly data = input.required<CatalogueData | undefined>();
  readonly omitLast = input(false);
  readonly picturesRouterLink = input<string[]>();
  protected readonly nodes = computed(() => {
    const data = this.data();
    if (!data) return [];
    const path = CatalogueService.pathToBreadcrumbs(data.brand, data.path);
    return this.omitLast() ? path.slice(0, -1) : path;
  });
}
