import type {OnInit} from '@angular/core';
import type {RouteParam} from '@utils/route-param';

import {ChangeDetectionStrategy, Component, inject, input} from '@angular/core';
import {PageEnvService} from '@services/page-env.service';
import {PageId} from '@services/page-id';

import {cutawayItems, CutawayList} from '../cutaway-list';

@Component({
  selector: 'app-cutaway-brands',
  imports: [CutawayList],
  templateUrl: './cutaway-brands.html',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class CutawayBrands implements OnInit {
  readonly #pageEnv = inject(PageEnvService);
  readonly page = input(Number.NaN, {
    transform: (value: RouteParam) => Number.parseInt((Array.isArray(value) ? value[0] : value) ?? '', 10),
  });

  protected readonly list = cutawayItems('brands', this.page);

  ngOnInit(): void {
    this.#pageEnv.set({pageId: PageId.GALLERIES});
  }
}
