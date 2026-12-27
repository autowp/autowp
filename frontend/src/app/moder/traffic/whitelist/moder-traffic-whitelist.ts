import type {OnInit} from '@angular/core';
import type {TrafficWhitelistItem} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, effect, inject} from '@angular/core';
import {rxResource, toSignal} from '@angular/core/rxjs-interop';
import {ActivatedRoute, RouterLink} from '@angular/router';
import {NotFoundService} from '@services/not-found';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {TrafficApi} from '@services/traffic-api';
import {pageNumber} from '@utils/route-param';
import {errorMessage, isNotFoundError} from 'app/api-error';
import {Paginator} from 'app/paginator/paginator/paginator';
import {map} from 'rxjs';

@Component({
  selector: 'app-moder-traffic-whitelist',
  imports: [RouterLink, Paginator],
  templateUrl: './moder-traffic-whitelist.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerTrafficWhitelist implements OnInit {
  readonly #trafficApi = inject(TrafficApi);
  readonly #notFound = inject(NotFoundService);
  readonly #pageEnv = inject(PageEnvService);
  readonly #route = inject(ActivatedRoute);

  readonly #page = toSignal(this.#route.queryParamMap.pipe(map((params) => pageNumber(params.getAll('page')))), {
    requireSync: true,
  });

  protected readonly itemsResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: `moder-traffic-whitelist-${this.#page()}`,
    params: () => this.#page(),
    stream: ({params: page}) => this.#trafficApi.whitelistPage(page),
  });

  protected readonly errorMessage = errorMessage;

  constructor() {
    effect(() => {
      if (isNotFoundError(this.itemsResource.error())) {
        this.#notFound.report();
      }
    });
  }

  protected deleteItem(item: TrafficWhitelistItem.AsProtobufJSON) {
    this.#trafficApi.removeWhitelist(item.ipAddress).subscribe(() => {
      this.itemsResource.reload();
    });
  }

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_TRAFFIC,
    });
  }
}
