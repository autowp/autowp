import {ChangeDetectionStrategy, Component, computed, effect, inject, signal, untracked} from '@angular/core';
import {RouterLink} from '@angular/router';
import {ModeratorAttention, PicturesRequest} from '@grpc/models';
import {NgbDropdown, NgbDropdownMenu, NgbDropdownToggle} from '@ng-bootstrap/ng-bootstrap';
import {errorMessage} from 'app/api-error';

import {ModerationSummary} from '../moderation-summary';

interface MenuItem {
  badgeClass?: string;
  count: null | number | undefined;
  icon: string;
  label: string;
  queryParams?: Record<string, string | undefined>;
  routerLink: string[];
}

@Component({
  selector: 'app-moder-menu',
  imports: [NgbDropdown, NgbDropdownToggle, NgbDropdownMenu, RouterLink],
  templateUrl: './moder-menu.html',
  styleUrl: './moder-menu.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerMenu {
  protected readonly summary = inject(ModerationSummary);
  protected readonly errorMessage = errorMessage;
  protected readonly open = signal(false);

  protected readonly items = computed<MenuItem[] | null>(() => {
    if (!this.summary.account()) return null;
    const counts = this.summary.counts();
    return [
      {
        count: counts?.inbox,
        icon: 'bi bi-grid-3x2-gap-fill',
        label: $localize`Inbox`,
        queryParams: {
          order: PicturesRequest.Order.ORDER_CREATED_AT_DESC,
          status: 'inbox',
        },
        routerLink: ['/moder/pictures'],
      },
      {
        count: counts?.similar,
        icon: 'bi bi-file-earmark-image',
        label: $localize`Similar pictures`,
        routerLink: ['/moder/pictures/similar'],
      },
      {
        count: counts?.attention,
        icon: 'bi bi-chat-fill',
        label: $localize`Comments`,
        queryParams: {
          moderator_attention: ModeratorAttention.REQUIRED,
        },
        routerLink: ['/moder/comments'],
      },
      {
        count: null,
        icon: 'bi bi-car-front',
        label: $localize`Items`,
        routerLink: ['/moder/items'],
      },
      {
        badgeClass: 'text-bg-danger',
        count: counts?.reports,
        icon: 'bi bi-flag-fill',
        label: $localize`Content reports`,
        routerLink: ['/moder/content-reports'],
      },
      {
        badgeClass: 'text-bg-danger',
        count: counts?.objections,
        icon: 'bi bi-shield-exclamation',
        label: $localize`GDPR suppression list`,
        queryParams: {hits_only: '1'},
        routerLink: ['/moder/gdpr-objections'],
      },
    ];
  });

  constructor() {
    effect(() => {
      if (this.open() && this.summary.account())
        untracked(() => {
          this.summary.opened();
        });
    });
  }
}
