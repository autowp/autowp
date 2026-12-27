import type {GetModerationSummaryResponse} from '@grpc/spec.pb';

import {httpResource} from '@angular/common/http';
import {ChangeDetectionStrategy, Component, computed, inject, signal} from '@angular/core';
import {RouterLink} from '@angular/router';
import {NgbDropdown, NgbDropdownMenu, NgbDropdownToggle} from '@ng-bootstrap/ng-bootstrap';
import {API_ORIGIN} from '@services/api-origin';
import {AuthService, Role} from '@services/auth-service';
import {ResourceStatus} from '@utils/resource-status/resource-status';

interface MenuItem {
  badgeClass?: string;
  count?: number | undefined;
  icon: string;
  label: string;
  queryParams?: Record<string, string | undefined>;
  routerLink: string[];
}

@Component({
  selector: 'app-moder-menu',
  imports: [NgbDropdown, NgbDropdownToggle, NgbDropdownMenu, RouterLink, ResourceStatus],
  templateUrl: './moder-menu.html',
  styleUrl: './moder-menu.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerMenu {
  protected readonly auth = inject(AuthService);
  readonly #url = inject(API_ORIGIN) + '/api/v3/moderation/summary';
  readonly #isModer = this.auth.hasRole(Role.MODER);
  protected readonly open = signal(false);
  protected readonly summary = httpResource<GetModerationSummaryResponse.AsProtobufJSON>(() =>
    this.open() && this.#isModer() && this.auth.account() ? {url: this.#url, transferCache: false} : undefined,
  );

  protected readonly items = computed<MenuItem[] | null>(() => {
    if (!this.#isModer()) return null;
    const counts = this.summary.hasValue() ? this.summary.value() : undefined;
    return [
      {
        count: counts?.inbox,
        icon: 'bi bi-grid-3x2-gap-fill',
        label: $localize`Inbox`,
        queryParams: {
          order: '1',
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
          moderator_attention: '1',
        },
        routerLink: ['/moder/comments'],
      },
      {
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
}
