import type {OnInit} from '@angular/core';
import type {ChartData, ChartParameters} from '@grpc/models';
import type {ChartOptions} from 'chart.js';

import {ChangeDetectionStrategy, Component, computed, inject, linkedSignal} from '@angular/core';
import {RouterLink} from '@angular/router';
import {AttrAttributeType} from '@grpc/models';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';
import {publicApiResource} from '@services/public-api-resource';
import {ResourceStatus} from '@utils/resource-status/resource-status';
import {getAttrsTranslation} from '@utils/translations';
import {BaseChartDirective, provideCharts, withDefaultRegisterables} from 'ng2-charts';

@Component({
  selector: 'app-chart',
  imports: [RouterLink, BaseChartDirective, ResourceStatus],
  templateUrl: './chart.html',
  providers: [provideCharts(withDefaultRegisterables())],
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class Chart implements OnInit {
  readonly #pageEnv = inject(PageEnvService);

  protected readonly parametersResource = publicApiResource<ChartParameters>(() => ({
    url: 'specification-charts',
  }));
  protected readonly parameters = computed(() =>
    this.parametersResource.hasValue()
      ? this.parametersResource.value().parameters.map(({id, name}) => ({id, name: getAttrsTranslation(name)}))
      : [],
  );
  protected readonly activeParameter = linkedSignal(() => this.parameters()[0]?.id);
  protected readonly chartOptions: ChartOptions<'line'> = {
    responsive: true,
  };

  protected readonly chartResource = publicApiResource<ChartData>(() => {
    const id = this.activeParameter();
    return id ? {url: 'specification-charts/' + id} : undefined;
  });
  protected readonly chart = computed(() => {
    const datasets = this.chartResource.hasValue() ? this.chartResource.value().datasets : [];
    const labels = [...new Set(datasets.flatMap(({values}) => Object.keys(values).map(Number)))].sort((a, b) => a - b);
    const data = datasets.map(({name, values}) => ({
      label: name,
      data: labels.map((year) => {
        const value = values[year];
        if (value?.type === AttrAttributeType.Id.FLOAT) return Number(value.floatValue);
        if (value?.type === AttrAttributeType.Id.INTEGER) return value.intValue;
        return null;
      }),
    }));
    return {labels, data};
  });

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.HOME});
  }
}
