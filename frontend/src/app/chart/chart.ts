import type {OnInit} from '@angular/core';
import type {ChartOptions} from 'chart.js';

import {ChangeDetectionStrategy, Component, inject, linkedSignal} from '@angular/core';
import {rxResource} from '@angular/core/rxjs-interop';
import {RouterLink} from '@angular/router';
import {AttrAttributeType, ChartDataRequest} from '@grpc/spec.pb';
import {AttrsClient} from '@grpc/spec.pbsc';
import {Empty} from '@ngx-grpc/well-known-types';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {getAttrsTranslation} from '@utils/translations';
import {BaseChartDirective, provideCharts, withDefaultRegisterables} from 'ng2-charts';
import {map} from 'rxjs';

@Component({
  selector: 'app-chart',
  imports: [RouterLink, BaseChartDirective, ResourceStatus],
  templateUrl: './chart.html',
  providers: [provideCharts(withDefaultRegisterables())],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Chart implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  readonly #attrsClient = inject(AttrsClient);

  protected readonly parametersResource = rxResource({
    // Seeds status as resolved from TransferState on hydration, avoiding a loading-state blink.
    id: 'chart-parameters',
    stream: () =>
      this.#attrsClient
        .getChartParameters(new Empty())
        .pipe(
          map((response) => (response.parameters ?? []).map(({id, name}) => ({id, name: getAttrsTranslation(name)}))),
        ),
  });
  protected readonly activeParameter = linkedSignal(() =>
    this.parametersResource.hasValue() ? this.parametersResource.value()[0]?.id : undefined,
  );
  protected readonly chartOptions: ChartOptions<'line'> = {
    responsive: true,
  };

  protected readonly chartResource = rxResource({
    params: () => this.activeParameter(),
    stream: ({params: id}) =>
      this.#attrsClient.getChartData(new ChartDataRequest({id})).pipe(
        map((response) => {
          const datasets = response.datasets ?? [];
          const labels = [...new Set(datasets.flatMap((dataset) => Object.keys(dataset.values).map(Number)))].sort(
            (a, b) => a - b,
          );
          const data = datasets.map((dataset) => ({
            label: dataset.name,
            data: labels.map((year) => {
              const value = dataset.values[year];
              if (value?.type === AttrAttributeType.Id.FLOAT) return value.floatValue;
              if (value?.type === AttrAttributeType.Id.INTEGER) return value.intValue;
              return null;
            }),
          }));
          return {labels, data};
        }),
      ),
  });

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.HOME});
  }
}
