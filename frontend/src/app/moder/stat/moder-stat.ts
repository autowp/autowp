import type {OnInit} from '@angular/core';
import type {StatsResponse} from '@grpc/spec.pb';

import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {NgbProgressbar} from '@ng-bootstrap/ng-bootstrap';
import {JsonApi} from '@services/json-api';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';

@Component({
  selector: 'app-moder-stat',
  imports: [ResourceStatus, RouterLink, NgbProgressbar],
  templateUrl: './moder-stat.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class ModerStat implements OnInit {
  readonly #jsonApi = inject(JsonApi);
  readonly #pageEnv = inject(PageEnvService);

  protected readonly statsResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: 'moder-stat-page',
    stream: () => this.#jsonApi.get<StatsResponse.AsProtobufJSON>('catalogue/statistics'),
  });

  ngOnInit(): void {
    this.#pageEnv.set({
      layout: {isAdminPage: true},
      pageId: PageId.MODER_STAT,
    });
  }
}
