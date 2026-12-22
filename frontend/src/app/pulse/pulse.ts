import type {OnInit} from '@angular/core';
import type {User} from '@grpc/spec.pb';
import type {ChartConfiguration} from 'chart.js';

import {ChangeDetectionStrategy, Component, computed, inject, signal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {PulseRequest} from '@grpc/spec.pb';
import {StatisticsClient} from '@grpc/spec.pbsc';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {UserService} from '@services/user';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {BaseChartDirective, provideCharts, withDefaultRegisterables} from 'ng2-charts';
import {map} from 'rxjs';

import {UserLink} from '../user/user/user-link';

interface Period {
  name: string;
  value: PulseRequest.Period;
}

@Component({
  selector: 'app-pulse',
  imports: [ResourceStatus, RouterLink, BaseChartDirective, UserLink],
  templateUrl: './pulse.html',
  providers: [provideCharts(withDefaultRegisterables())],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Pulse implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  readonly #statisticsClient = inject(StatisticsClient);
  readonly #usersService = inject(UserService);

  protected readonly periods: Period[] = [
    {name: $localize`Day`, value: PulseRequest.Period.DEFAULT},
    {name: $localize`Month`, value: PulseRequest.Period.MONTH},
    {name: $localize`Year`, value: PulseRequest.Period.YEAR},
  ];

  protected readonly period = signal<PulseRequest.Period>(PulseRequest.Period.DEFAULT);

  protected readonly chartOptions: ChartConfiguration<'bar', never, never>['options'] = {
    responsive: true,
    scales: {
      x: {
        stacked: true,
      },
      y: {
        stacked: true,
      },
    },
  };

  protected readonly dataResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: 'pulse-page',
    params: () => this.period(),
    stream: ({params: period}) => this.#statisticsClient.getPulse(new PulseRequest({period})),
  });

  // Guard reads of a resource that may be in an error state.
  protected readonly dataData = computed(() => (this.dataResource.hasValue() ? this.dataResource.value() : undefined));

  protected readonly usersResource = rxResource({
    id: 'pulse-users',
    params: () => this.dataData(),
    stream: ({params}) =>
      this.#usersService
        .getUserMap$((params.grid ?? []).map(({userId}) => userId).filter((id) => id !== '0'))
        .pipe(map((users): Record<string, User> => Object.fromEntries(users))),
  });

  protected readonly series = computed(() => {
    const users = this.usersResource.hasValue() ? this.usersResource.value() : undefined;
    return (this.dataData()?.grid ?? []).map(({userId, color, line}) => {
      const user = users?.[userId];
      const label = userId === '0' ? $localize`Other participants` : (user?.name ?? '#' + userId);
      return {color, data: line, label, user, userId};
    });
  });

  protected readonly datasets = computed(() =>
    this.series().map(({color, data, label}) => ({
      backgroundColor: color,
      data,
      label,
    })),
  );

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.PULSE});
  }
}
