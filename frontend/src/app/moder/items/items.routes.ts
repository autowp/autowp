import type {Routes} from '@angular/router';

import {CreateItemRequest} from '@grpc/spec.pb';

import {carsModerGuard, moderGuard} from '../../moder.guard';

export const routes: Routes = [
  {
    canActivate: [moderGuard],
    loadComponent: () => import('./alpha/moder-items-alpha').then((m) => m.ModerItemsAlpha),
    path: 'alpha',
    title: $localize`Alphabetical vehicles list`,
  },
  {
    canActivate: [moderGuard],
    loadComponent: () => import('./too-big/moder-items-too-big').then((m) => m.ModerItemsTooBig),
    path: 'too-big',
    title: $localize`Too big`,
  },
  {
    canActivate: [moderGuard],
    data: {creationMode: CreateItemRequest.Mode.MODE_UNSPECIFIED},
    loadComponent: () => import('./new/moder-items-new').then((m) => m.ModerItemsNew),
    path: 'new',
  },
  {
    children: [
      {
        canActivate: [moderGuard],
        data: {creationMode: CreateItemRequest.Mode.MODE_GROUP_CHILDREN},
        loadComponent: () => import('./new/moder-items-new').then((m) => m.ModerItemsNew),
        path: 'organize',
        title: $localize`Organize`,
      },
      {
        canActivate: [moderGuard],
        data: {creationMode: CreateItemRequest.Mode.MODE_GROUP_PICTURES},
        loadComponent: () => import('./new/moder-items-new').then((m) => m.ModerItemsNew),
        path: 'organize-pictures',
        title: $localize`Organize pictures`,
      },
      {
        canActivate: [moderGuard, carsModerGuard],
        loadComponent: () =>
          import('./item/select-parent/moder-items-item-select-parent').then((m) => m.ModerItemsItemSelectParent),
        path: 'select-parent',
        title: $localize`Parent selection`,
      },
      {
        canActivate: [moderGuard],
        loadComponent: () => import('./item/moder-items-item').then((m) => m.ModerItemsItem),
        path: '',
      },
    ],
    path: 'item/:id',
  },
  {
    canActivate: [moderGuard],
    loadComponent: () => import('./moder-items').then((m) => m.ModerItems),
    path: '',
    title: $localize`Items`,
  },
];
