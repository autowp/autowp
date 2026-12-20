import type {ActivatedRoute} from '@angular/router';

import {computed} from '@angular/core';
import {toSignal} from '@angular/core/rxjs-interop';
import {map} from 'rxjs';

import type {CatalogueData} from '../catalogue-service';

export function vehicleRoute(route: ActivatedRoute) {
  const param = (name: string) => toSignal(route.paramMap.pipe(map((params) => params.get(name))), {requireSync: true});
  const brand = param('brand');
  const path = param('path');
  const type = param('type');
  const params = computed(() => ({brand: brand(), path: path(), type: type()}));
  const key = computed(() => [brand(), path(), type()].join('-'));
  return {params, key};
}

export function vehicleLink(data: CatalogueData | undefined, exact = false) {
  if (!data) return undefined;
  return ['/', data.brand.catname, ...data.path.map((node) => node.catname), ...(exact ? ['exact'] : [])];
}
