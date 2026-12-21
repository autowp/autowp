import type {Routes} from '@angular/router';

import {pictureDateGuard} from '@services/picture-date.guard';

export const routes: Routes = [
  {
    loadComponent: () => import('./inbox-page').then((m) => m.InboxPage),
    path: '',
    pathMatch: 'full',
    title: $localize`Inbox`,
  },
  {
    loadComponent: () => import('./inbox-page').then((m) => m.InboxPage),
    path: ':brand',
    title: $localize`Inbox`,
  },
  {
    loadComponent: () => import('./inbox-page').then((m) => m.InboxPage),
    canActivate: [pictureDateGuard],
    path: ':brand/:date',
    title: $localize`Inbox`,
  },
];
