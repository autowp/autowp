import type {Routes} from '@angular/router';

import {pictureDateGuard} from '@services/picture-date.guard';

export const routes: Routes = [
  {
    loadComponent: () => import('./new-pictures-page').then((m) => m.NewPicturesPage),
    canActivate: [pictureDateGuard],
    path: ':date',
    title: $localize`New pictures`,
  },
  {
    loadComponent: () => import('./new-pictures-page').then((m) => m.NewPicturesPage),
    canActivate: [pictureDateGuard],
    path: ':date/:page',
    title: $localize`New pictures`,
  },
  {
    loadComponent: () => import('./item/new-item').then((m) => m.NewItem),
    canActivate: [pictureDateGuard],
    path: ':date/item/:item_id',
    title: $localize`New pictures`,
  },
  {
    loadComponent: () => import('./item/new-item').then((m) => m.NewItem),
    canActivate: [pictureDateGuard],
    path: ':date/item/:item_id/:page',
    title: $localize`New pictures`,
  },
  {
    loadComponent: () => import('./new-pictures-page').then((m) => m.NewPicturesPage),
    path: '',
    title: $localize`New pictures`,
  },
];
