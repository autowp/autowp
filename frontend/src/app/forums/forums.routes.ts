import type {Routes} from '@angular/router';

import {inject} from '@angular/core';
import {Router} from '@angular/router';
import {AuthService, Role} from '@services/auth-service';
import {authGuard} from 'app/auth.guard';
import {map} from 'rxjs';

function forumModerator() {
  const router = inject(Router);
  return inject(AuthService)
    .hasRole$(Role.FORUMS_MODER)
    .pipe(map((allowed) => allowed || router.createUrlTree(['/error-403'])));
}

export const routes: Routes = [
  {
    loadComponent: () => import('./move-message/forums-move-message').then((m) => m.ForumsMoveMessage),
    canActivate: [forumModerator],
    path: 'move-message',
    title: $localize`Move`,
  },
  {
    loadComponent: () => import('./move-topic/forums-move-topic').then((m) => m.ForumsMoveTopic),
    canActivate: [forumModerator],
    path: 'move-topic',
    title: $localize`Move`,
  },
  {
    loadComponent: () => import('./new-topic/forums-new-topic').then((m) => m.ForumsNewTopic),
    path: 'new-topic/:themeId',
    title: $localize`New topic`,
  },
  {
    loadComponent: () => import('./subscriptions/forums-subscriptions').then((m) => m.ForumsSubscriptions),
    canActivate: [authGuard],
    path: 'subscriptions',
    title: $localize`Forums`,
  },
  {
    loadComponent: () => import('./topic/forums-topic').then((m) => m.ForumsTopic),
    path: 'topic/:topic_id',
    title: $localize`Forums`,
  },
  {
    loadComponent: () => import('./message/message').then((m) => m.Message),
    path: 'message/:message_id',
    title: $localize`Forums`,
  },
  {
    loadComponent: () => import('./forums').then((m) => m.Forums),
    path: ':theme_id',
    title: $localize`Forums`,
  },
  {
    loadComponent: () => import('./forums').then((m) => m.Forums),
    path: '',
    title: $localize`Forums`,
  },
];
