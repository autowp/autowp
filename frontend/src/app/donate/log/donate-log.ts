import type {OnInit} from '@angular/core';
import type {DonationsTransactionsResponse, User} from '@grpc/spec.pb';

import {CurrencyPipe, DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, computed, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {NgbTooltip} from '@ng-bootstrap/ng-bootstrap';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {publicApiResource} from '@services/public-api-resource';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {TimeAgoPipe} from '@utils/time-ago.pipe';
import {map} from 'rxjs';

import {UserLink} from '../../user/user/user-link';

@Component({
  selector: 'app-donate-log',
  imports: [ResourceStatus, RouterLink, NgbTooltip, UserLink, CurrencyPipe, DatePipe, TimeAgoPipe],
  templateUrl: './donate-log.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DonateLog implements OnInit {
  readonly #userService = inject(UserService);
  readonly #pageEnv = inject(PageEnvService);
  protected readonly itemsResource = publicApiResource<DonationsTransactionsResponse.AsProtobufJSON>(() => ({
    url: 'donations/transactions',
  }));
  readonly #userIds = computed(() => {
    if (!this.itemsResource.hasValue()) return undefined;
    const ids = (this.itemsResource.value().items ?? []).map((item) => item.userId).filter((id) => id && id !== '0');
    return ids.length ? [...new Set(ids)] : undefined;
  });
  readonly #usersResource = rxResource({
    id: 'donate-log-users',
    params: () => this.#userIds(),
    stream: ({params: ids}) => this.#userService.getUserMap$(ids).pipe(map((users) => Object.fromEntries(users))),
  });
  protected readonly users = computed<Record<string, User.AsProtobufJSON>>(() =>
    this.#usersResource.hasValue() ? this.#usersResource.value() : {},
  );

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.DONATE});
  }
}
